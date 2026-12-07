package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strings"
	"time"

	"maintainerd/db"
	"maintainerd/dotproject"
	"maintainerd/lfx"
	"maintainerd/model"
	"maintainerd/provenance"
)

// A project-scoped sync runs the same pipeline as the dot-project-sync
// CronJob (.project discovery, LFX enrichment of managed-team members,
// auto-add, team reconciliation) for one project. It authenticates with the
// LFX M2M client the CronJob uses, so nobody pastes a personal token, and the
// auto-add settings match the CronJob's defaults (no foundation CSV check).
const (
	projectLFXSyncTimeout    = 10 * time.Minute
	projectLFXSyncDelay      = 250 * time.Millisecond
	projectLFXSyncLFXTimeout = 30 * time.Second
)

var (
	errLFXM2MNotConfigured = errors.New("LFX M2M credentials (LFX_CLIENT_ID and LFX_CLIENT_SECRET) are not configured")
	errProjectSyncRunning  = errors.New("an LFX sync is already running for this project")
)

// newLFXM2MClient builds an LFX client that mints its own short-lived token
// from LFX_CLIENT_ID/LFX_CLIENT_SECRET. ctx bounds token requests, so it must
// outlive the HTTP request that started the run.
func newLFXM2MClient(ctx context.Context, delay, timeout time.Duration) (lfxEnrichmentClient, error) {
	clientID := strings.TrimSpace(os.Getenv("LFX_CLIENT_ID"))
	clientSecret := strings.TrimSpace(os.Getenv("LFX_CLIENT_SECRET"))
	switch {
	case clientID == "" && clientSecret == "":
		return nil, errLFXM2MNotConfigured
	case clientID == "" || clientSecret == "":
		return nil, fmt.Errorf("LFX_CLIENT_ID and LFX_CLIENT_SECRET must both be set; %s", lfx.TokenHelp)
	}
	client := newLFXHTTPClient("", "", delay, timeout)
	client.TokenSource = lfx.NewClientCredentialsTokenSource(ctx, client.HTTPClient, clientID, clientSecret,
		envOr("LFX_TOKEN_URL", lfx.DefaultTokenURL), envOr("LFX_AUDIENCE", lfx.DefaultAudience))
	return client, nil
}

// startProjectLFXSync starts a background sync of one project and returns the
// queued run. It returns errLFXM2MNotConfigured when the server has no M2M
// credential and errProjectSyncRunning when the project already has a run in
// flight. The run outlives the caller's request.
func (s *server) startProjectLFXSync(project model.Project, requestedBy string, staffID *uint) (lfxEnrichmentRun, error) {
	if strings.TrimSpace(s.githubToken) == "" {
		return lfxEnrichmentRun{}, errors.New("GITHUB_API_TOKEN is required to read the project's .project repository")
	}
	factory := s.newLFXM2MClient
	if factory == nil {
		factory = newLFXM2MClient
	}
	ctx, cancel := context.WithTimeout(context.Background(), projectLFXSyncTimeout)
	client, err := factory(ctx, projectLFXSyncDelay, projectLFXSyncLFXTimeout)
	if err != nil {
		cancel()
		return lfxEnrichmentRun{}, err
	}
	now := time.Now().UTC()
	run, ok := s.ensureLFXRuns().CreateExclusive(&lfxEnrichmentRun{
		Status:             lfxRunRunning,
		RequestedBy:        requestedBy,
		CreatedAt:          now,
		StartedAt:          &now,
		RequestDelay:       projectLFXSyncDelay.String(),
		LFXTimeout:         projectLFXSyncLFXTimeout.String(),
		SyncTimeout:        projectLFXSyncTimeout.String(),
		AutoAddMaintainers: true,
		ProjectID:          project.ID,
		ProjectName:        project.Name,
	})
	if !ok {
		cancel()
		return lfxEnrichmentRun{}, errProjectSyncRunning
	}
	go func() { //nolint:gosec // the sync must outlive the request context
		defer cancel()
		s.runProjectLFXSync(ctx, run.ID, client, project, requestedBy, staffID)
	}()
	return run, nil
}

func (s *server) runProjectLFXSync(ctx context.Context, runID string, client lfxEnrichmentClient, project model.Project, requestedBy string, staffID *uint) {
	var summary dotproject.SyncSummary
	err := client.CheckToken(ctx)
	if err != nil {
		err = lfx.PlatformAccessError(err)
	} else {
		githubClient := s.githubClientForToken(ctx, s.githubToken)
		syncer := &dotproject.Syncer{
			Store: s.store,
			Discoverer: &dotproject.Discoverer{
				Client: &dotproject.GitHubRepositoryClient{Client: githubClient},
			},
			AutoAdder: &dotproject.AutoMaintainerAdder{
				Store:              s.store,
				LFX:                lfxIdentityResolver{client: client},
				GitHubProfiles:     &dotproject.GitHubUserProfileClient{Client: githubClient},
				Provenance:         provenance.NewResolver(githubClient),
				Actor:              requestedBy,
				AutoAddMaintainers: true,
			},
			// EnrichAll stays off and MaxLookups unlimited: every managed-team
			// member of this project is looked up, and nobody else.
			Enricher: &lfx.Enricher{
				Store:    s.store,
				Client:   client,
				Progress: s.lfxProgressUpdater(runID),
			},
			Progress: s.lfxSyncProgressUpdater(runID),
		}
		summary, err = syncer.SyncOne(ctx, project)
	}

	finishedAt := time.Now().UTC()
	s.ensureLFXRuns().Update(runID, func(run *lfxEnrichmentRun) {
		run.FinishedAt = &finishedAt
		run.Current = ""
		run.CurrentProject = ""
		applyLFXRunSummary(run, summary.Enrichment)
		run.AutoAddAuditFailures = summary.AutoAdd.AuditFailures
		switch {
		case err != nil:
			run.Status = lfxRunFailed
			run.Error = err.Error()
		case summary.AutoAdd.AuditFailures > 0:
			run.Status = lfxRunDegraded
		default:
			run.Status = lfxRunSucceeded
		}
	})
	s.logProjectLFXSync(runID, requestedBy, staffID, project, summary, err)
}

func (s *server) logProjectLFXSync(runID, requestedBy string, staffID *uint, project model.Project, summary dotproject.SyncSummary, runErr error) {
	if s == nil || s.store == nil || s.store.DB() == nil {
		return
	}
	metadata := map[string]any{
		"run_id":                  runID,
		"requested_by":            requestedBy,
		"project":                 project.Name,
		"attempted":               summary.Enrichment.Attempted,
		"matched":                 summary.Enrichment.Matched,
		"ambiguous":               summary.Enrichment.Ambiguous,
		"unmatched":               summary.Enrichment.Unmatched,
		"errored":                 summary.Enrichment.Errored,
		"auto_add_candidates":     summary.AutoAdd.Candidates,
		"auto_add_created":        summary.AutoAdd.CreatedMaintainers,
		"auto_add_linked":         summary.AutoAdd.LinkedMaintainers,
		"auto_add_errored":        summary.AutoAdd.Errored,
		"auto_add_audit_failures": summary.AutoAdd.AuditFailures,
	}
	action := "PROJECT_LFX_SYNC_SUCCEEDED"
	message := fmt.Sprintf("LFX sync of %s completed (run %s, requested by %s)", project.Name, runID, requestedBy)
	if runErr != nil {
		action = "PROJECT_LFX_SYNC_FAILED"
		message = fmt.Sprintf("LFX sync of %s failed (run %s, requested by %s)", project.Name, runID, requestedBy)
		metadata["error"] = runErr.Error()
	}
	body, err := json.Marshal(metadata)
	if err != nil {
		s.logger.Printf("web-bff: project LFX sync audit metadata encode error: %v", err)
		return
	}
	event := model.AuditLog{StaffID: staffID, Action: action, Message: message, Metadata: string(body), ProjectID: &project.ID}
	if err := s.store.DB().Create(&event).Error; err != nil {
		s.logger.Printf("web-bff: project LFX sync audit log failed: %v", err)
	}
}

// handleProjectLFXSync serves POST /api/projects/{id}/lfx-sync, re-running the
// project's sync on demand to pick up maintainer changes since it was added.
func (s *server) handleProjectLFXSync(w http.ResponseWriter, r *http.Request) {
	session := sessionFromContext(r.Context())
	if session == nil || session.Role != roleStaff {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	id, err := parseIDParam(strings.TrimSuffix(r.URL.Path, "/lfx-sync"), "/api/projects/")
	if err != nil {
		http.Error(w, "invalid project id", http.StatusBadRequest)
		return
	}
	project, err := s.store.GetProjectByID(id)
	if err != nil {
		if errors.Is(err, db.ErrProjectNotFound) {
			http.Error(w, "project not found", http.StatusNotFound)
			return
		}
		s.logger.Printf("web-bff: lfx sync project lookup id=%d err=%v", id, err)
		http.Error(w, "failed to load project", http.StatusInternalServerError)
		return
	}
	run, err := s.startProjectLFXSync(*project, session.Login, lookupStaffID(s.store, session.Login))
	switch {
	case errors.Is(err, errProjectSyncRunning):
		http.Error(w, err.Error(), http.StatusConflict)
		return
	case errors.Is(err, errLFXM2MNotConfigured):
		http.Error(w, err.Error(), http.StatusServiceUnavailable)
		return
	case err != nil:
		s.logger.Printf("web-bff: lfx sync start project=%d err=%v", id, err)
		http.Error(w, "failed to start LFX sync", http.StatusInternalServerError)
		return
	}
	w.Header().Set(headerContentType, contentTypeJSON)
	w.WriteHeader(http.StatusAccepted)
	if err := json.NewEncoder(w).Encode(run); err != nil {
		s.logger.Printf("web-bff: handleProjectLFXSync encode error: %v", err)
	}
}
