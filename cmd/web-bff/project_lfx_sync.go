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
	projectLFXTriggerCreate = "project_create"
	projectLFXTriggerManual = "manual"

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
// queued run. trigger says why it ran (projectLFXTriggerCreate or
// projectLFXTriggerManual) and is recorded in the audit log. It returns errLFXM2MNotConfigured when the server has no M2M
// credential and errProjectSyncRunning when the project already has a run in
// flight. The run outlives the caller's request.
func (s *server) startProjectLFXSync(project model.Project, trigger, requestedBy string, staffID *uint) (lfxEnrichmentRun, error) {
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
	s.auditProjectLFX(staffID, project.ID, nil, "PROJECT_LFX_SYNC_STARTED",
		fmt.Sprintf("LFX sync of %s started (run %s, %s, requested by %s)", project.Name, run.ID, trigger, requestedBy),
		map[string]any{"run_id": run.ID, "trigger": trigger, "requested_by": requestedBy, "project": project.Name})
	go func() { //nolint:gosec // the sync must outlive the request context
		defer cancel()
		s.runProjectLFXSync(ctx, run.ID, client, project, trigger, requestedBy, staffID)
	}()
	return run, nil
}

func (s *server) runProjectLFXSync(ctx context.Context, runID string, client lfxEnrichmentClient, project model.Project, trigger, requestedBy string, staffID *uint) {
	var summary dotproject.SyncSummary
	var fossaResult fossaEmailSyncResult
	err := client.CheckToken(ctx)
	if err != nil {
		err = lfx.PlatformAccessError(err)
	} else {
		// Snapshot who already has an email so that only emails this sync
		// finds (on new maintainers or ones that had none) reach FOSSA.
		hadEmail := s.activeMaintainersWithEmail(project.ID)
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
		if err == nil {
			fossaResult = s.addFoundEmailsToFossa(project, hadEmail, requestedBy, staffID)
		}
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
	s.logProjectLFXSync(runID, trigger, requestedBy, staffID, project, summary, fossaResult, err)
}

// fossaEmailSyncResult counts what the post-sync FOSSA step did.
type fossaEmailSyncResult struct {
	EmailsFound int // existing maintainers whose missing email LFX supplied
	Invited     int
	Failed      int
	Skipped     int // maintainers with an email but no way to invite them now
}

// activeMaintainersWithEmail returns the IDs of the project's active
// maintainers that already have a usable email.
func (s *server) activeMaintainersWithEmail(projectID uint) map[uint]struct{} {
	result := make(map[uint]struct{})
	maintainers, err := s.store.GetMaintainersByProject(projectID)
	if err != nil {
		s.logger.Printf("web-bff: project %d email snapshot failed: %v", projectID, err)
		return result
	}
	standings, err := s.store.ProjectStandings(projectID)
	if err != nil {
		s.logger.Printf("web-bff: project %d standings snapshot failed: %v", projectID, err)
		return result
	}
	for _, m := range maintainers {
		if standings[m.ID] == model.StandingActive && preferredMaintainerServiceEmail(m) != "" {
			result[m.ID] = struct{}{}
		}
	}
	return result
}

// addFoundEmailsToFossa adds to the FOSSA team every active maintainer of the
// project whose email this sync found. A maintainer row with no email takes
// the email from a confident (exact or strong) LFX match; it is only filled
// while still missing, so an email a human set is never overwritten. Every
// step is recorded in the audit log, by GitHub handle rather than email.
func (s *server) addFoundEmailsToFossa(project model.Project, hadEmail map[uint]struct{}, requestedBy string, staffID *uint) fossaEmailSyncResult {
	result := fossaEmailSyncResult{}
	maintainers, err := s.store.GetMaintainersByProject(project.ID)
	if err != nil {
		s.logger.Printf("web-bff: project %d maintainers for FOSSA step: %v", project.ID, err)
		return result
	}
	standings, err := s.store.ProjectStandings(project.ID)
	if err != nil {
		s.logger.Printf("web-bff: project %d standings for FOSSA step: %v", project.ID, err)
		return result
	}
	for _, m := range maintainers {
		if standings[m.ID] != model.StandingActive {
			continue
		}
		if _, known := hadEmail[m.ID]; known {
			continue
		}
		maintainerID := m.ID
		if preferredMaintainerServiceEmail(m) == "" {
			email := s.confidentLFXEmail(m.ID)
			if email == "" {
				continue
			}
			update := s.store.DB().Model(&model.Maintainer{}).
				Where("id = ? AND (email IS NULL OR email = '' OR email = ?)", m.ID, "EMAIL_MISSING").
				Update("email", email)
			if update.Error != nil || update.RowsAffected == 0 {
				continue
			}
			m.Email = email
			result.EmailsFound++
			s.auditProjectLFX(staffID, project.ID, &maintainerID, "PROJECT_LFX_SYNC_EMAIL_FOUND",
				fmt.Sprintf("LFX supplied an email for %s on %s", m.GitHubAccount, project.Name),
				map[string]any{"github": m.GitHubAccount, "source": "lfx", "requested_by": requestedBy})
		}
		if _, err := s.fossaClient(); err != nil {
			result.Skipped++
			s.auditProjectLFX(staffID, project.ID, &maintainerID, "PROJECT_LFX_SYNC_FOSSA_SKIPPED",
				fmt.Sprintf("Not adding %s to FOSSA: %v", m.GitHubAccount, err),
				map[string]any{"github": m.GitHubAccount, "reason": err.Error()})
			continue
		}
		if err := s.inviteMaintainerToFossa(m); err != nil {
			result.Failed++
			s.auditProjectLFX(staffID, project.ID, &maintainerID, "PROJECT_LFX_SYNC_FOSSA_INVITE_FAILED",
				fmt.Sprintf("Adding %s to FOSSA failed: %v", m.GitHubAccount, err),
				map[string]any{"github": m.GitHubAccount, "error": err.Error()})
			continue
		}
		result.Invited++
		s.auditProjectLFX(staffID, project.ID, &maintainerID, "PROJECT_LFX_SYNC_FOSSA_INVITED",
			fmt.Sprintf("Added %s to the FOSSA team list for %s", m.GitHubAccount, project.Name),
			map[string]any{"github": m.GitHubAccount, "requested_by": requestedBy})
	}
	return result
}

// confidentLFXEmail returns the email from the maintainer's latest LFX match
// when that match is exact or strong, and "" otherwise. Weak matches (a
// username coincidence, an unclaimed profile) must not choose where a FOSSA
// invitation goes.
func (s *server) confidentLFXEmail(maintainerID uint) string {
	observation, err := s.store.GetLatestMaintainerIdentityObservation("lfx", maintainerID)
	if err != nil || observation == nil || observation.MatchStatus != "matched" {
		return ""
	}
	if observation.Confidence != "exact" && observation.Confidence != "strong" {
		return ""
	}
	email := strings.TrimSpace(observation.Email)
	if !strings.Contains(email, "@") {
		return ""
	}
	return email
}

// auditProjectLFX writes one audit row for a project-scoped LFX sync event.
func (s *server) auditProjectLFX(staffID *uint, projectID uint, maintainerID *uint, action, message string, metadata map[string]any) {
	if s == nil || s.store == nil || s.store.DB() == nil {
		return
	}
	body, err := json.Marshal(metadata)
	if err != nil {
		s.logger.Printf("web-bff: %s audit metadata encode error: %v", action, err)
		return
	}
	event := model.AuditLog{StaffID: staffID, ProjectID: &projectID, MaintainerID: maintainerID, Action: action, Message: message, Metadata: string(body)}
	if err := s.store.DB().Create(&event).Error; err != nil {
		s.logger.Printf("web-bff: %s audit log failed: %v", action, err)
	}
}

func (s *server) logProjectLFXSync(runID, trigger, requestedBy string, staffID *uint, project model.Project, summary dotproject.SyncSummary, fossa fossaEmailSyncResult, runErr error) {
	metadata := map[string]any{
		"run_id":                  runID,
		"trigger":                 trigger,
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
		"emails_found":            fossa.EmailsFound,
		"fossa_invited":           fossa.Invited,
		"fossa_failed":            fossa.Failed,
		"fossa_skipped":           fossa.Skipped,
	}
	action := "PROJECT_LFX_SYNC_SUCCEEDED"
	message := fmt.Sprintf("LFX sync of %s completed (run %s, %s, requested by %s)", project.Name, runID, trigger, requestedBy)
	if runErr != nil {
		action = "PROJECT_LFX_SYNC_FAILED"
		message = fmt.Sprintf("LFX sync of %s failed (run %s, %s, requested by %s)", project.Name, runID, trigger, requestedBy)
		metadata["error"] = runErr.Error()
	}
	s.auditProjectLFX(staffID, project.ID, nil, action, message, metadata)
}

// lastProjectLFXSync reports when the project's most recent LFX sync finished
// and how ("succeeded" or "failed"), from the audit log.
func (s *server) lastProjectLFXSync(projectID uint) (*time.Time, string) {
	var event model.AuditLog
	err := s.store.DB().
		Where("project_id = ? AND action IN ?", projectID, []string{"PROJECT_LFX_SYNC_SUCCEEDED", "PROJECT_LFX_SYNC_FAILED"}).
		Order("created_at DESC, id DESC").
		Limit(1).
		Find(&event).Error
	if err != nil || event.ID == 0 {
		return nil, ""
	}
	status := "succeeded"
	if event.Action == "PROJECT_LFX_SYNC_FAILED" {
		status = "failed"
	}
	at := event.CreatedAt
	return &at, status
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
	run, err := s.startProjectLFXSync(*project, projectLFXTriggerManual, session.Login, lookupStaffID(s.store, session.Login))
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
