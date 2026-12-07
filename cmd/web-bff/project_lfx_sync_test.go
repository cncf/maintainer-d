package main

import (
	"context"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"maintainerd/db"
	"maintainerd/model"

	"github.com/google/go-github/v55/github"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// githubAlwaysNotFound answers every GitHub call with 404, so discovery sees
// a project with no .project repo and the sync completes without the network.
func githubAlwaysNotFound(t *testing.T) func(context.Context, string) *github.Client {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, `{"message":"Not Found"}`, http.StatusNotFound)
	}))
	t.Cleanup(srv.Close)
	return func(context.Context, string) *github.Client {
		client := github.NewClient(nil)
		base, _ := url.Parse(srv.URL + "/")
		client.BaseURL = base
		return client
	}
}

func TestLFXEnrichmentRunStoreCreateExclusiveBlocksConcurrentProjectRuns(t *testing.T) {
	t.Parallel()
	store := newLFXEnrichmentRunStore()

	first, ok := store.CreateExclusive(&lfxEnrichmentRun{Status: lfxRunRunning, ProjectID: 7})
	require.True(t, ok)
	_, ok = store.CreateExclusive(&lfxEnrichmentRun{Status: lfxRunRunning, ProjectID: 7})
	assert.False(t, ok, "a second run for the same project must be refused while one is running")
	_, ok = store.CreateExclusive(&lfxEnrichmentRun{Status: lfxRunRunning, ProjectID: 8})
	assert.True(t, ok, "other projects are unaffected")

	store.Update(first.ID, func(run *lfxEnrichmentRun) { run.Status = lfxRunSucceeded })
	_, ok = store.CreateExclusive(&lfxEnrichmentRun{Status: lfxRunRunning, ProjectID: 7})
	assert.True(t, ok, "a finished run no longer blocks the project")
}

func TestNewLFXM2MClientRequiresBothCredentials(t *testing.T) {
	t.Setenv("LFX_CLIENT_ID", "")
	t.Setenv("LFX_CLIENT_SECRET", "")
	_, err := newLFXM2MClient(context.Background(), time.Millisecond, time.Second)
	require.ErrorIs(t, err, errLFXM2MNotConfigured)

	t.Setenv("LFX_CLIENT_ID", "id-only")
	_, err = newLFXM2MClient(context.Background(), time.Millisecond, time.Second)
	require.Error(t, err)
	assert.NotErrorIs(t, err, errLFXM2MNotConfigured)

	t.Setenv("LFX_CLIENT_SECRET", "secret")
	client, err := newLFXM2MClient(context.Background(), time.Millisecond, time.Second)
	require.NoError(t, err)
	assert.NotNil(t, client)
}

func projectSyncTestServer(t *testing.T, role string) (*server, *model.Project, *http.Cookie) {
	t.Helper()
	dbConn := setupPostgresTestDB(t)
	store := db.NewSQLStore(dbConn)
	now := time.Now().UTC()
	require.NoError(t, dbConn.Create(&model.StaffMember{Name: "Staff Tester", GitHubAccount: "staff-tester", Email: "staff@example.org"}).Error)
	project := model.Project{Name: "Project Sync", Maturity: model.Sandbox, GitHubOrg: "project-sync"}
	require.NoError(t, dbConn.Create(&project).Error)

	s := &server{
		store:        store,
		sessions:     newSessionStore(log.New(io.Discard, "", 0)),
		cookieName:   defaultSessionCookieName,
		logger:       log.New(io.Discard, "", 0),
		githubToken:  "gh-token",
		githubClient: githubAlwaysNotFound(t),
		newLFXM2MClient: func(context.Context, time.Duration, time.Duration) (lfxEnrichmentClient, error) {
			return fakeLFXEnrichmentClient{}, nil
		},
	}
	s.sessions.Set(session{ID: "sess", Login: "staff-tester", Role: role, CreatedAt: now, ExpiresAt: now.Add(time.Hour)})
	return s, &project, &http.Cookie{Name: s.cookieName, Value: "sess"}
}

func postProjectLFXSync(s *server, project *model.Project, cookie *http.Cookie) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, "/api/projects/"+strconv.FormatUint(uint64(project.ID), 10)+"/lfx-sync", strings.NewReader(""))
	req.AddCookie(cookie)
	rec := httptest.NewRecorder()
	s.requireSession(http.HandlerFunc(s.handleProject)).ServeHTTP(rec, req)
	return rec
}

func TestProjectLFXSyncRunsInBackgroundAndAudits(t *testing.T) {
	s, project, cookie := projectSyncTestServer(t, roleStaff)

	rec := postProjectLFXSync(s, project, cookie)
	require.Equal(t, http.StatusAccepted, rec.Code)
	var created lfxEnrichmentRun
	require.NoError(t, json.NewDecoder(rec.Body).Decode(&created))
	assert.Equal(t, project.ID, created.ProjectID)
	assert.Equal(t, "Project Sync", created.ProjectName)

	require.Eventually(t, func() bool {
		run, ok := s.lfxRuns.Get(created.ID)
		return ok && run.Status != lfxRunRunning
	}, 5*time.Second, 20*time.Millisecond)
	run, _ := s.lfxRuns.Get(created.ID)
	assert.Equal(t, lfxRunSucceeded, run.Status, run.Error)

	var audit model.AuditLog
	require.NoError(t, s.store.DB().Where("action = ?", "PROJECT_LFX_SYNC_SUCCEEDED").First(&audit).Error)
	require.NotNil(t, audit.ProjectID)
	assert.Equal(t, project.ID, *audit.ProjectID)
}

func TestProjectLFXSyncReportsMissingCredentialAndConflict(t *testing.T) {
	s, project, cookie := projectSyncTestServer(t, roleStaff)

	s.newLFXM2MClient = func(context.Context, time.Duration, time.Duration) (lfxEnrichmentClient, error) {
		return nil, errLFXM2MNotConfigured
	}
	assert.Equal(t, http.StatusServiceUnavailable, postProjectLFXSync(s, project, cookie).Code)

	s.newLFXM2MClient = func(context.Context, time.Duration, time.Duration) (lfxEnrichmentClient, error) {
		return fakeLFXEnrichmentClient{}, nil
	}
	s.ensureLFXRuns().Create(&lfxEnrichmentRun{Status: lfxRunRunning, ProjectID: project.ID})
	assert.Equal(t, http.StatusConflict, postProjectLFXSync(s, project, cookie).Code)
}

func TestProjectLFXSyncIsStaffOnly(t *testing.T) {
	s, project, cookie := projectSyncTestServer(t, roleMaintainer)
	assert.Equal(t, http.StatusForbidden, postProjectLFXSync(s, project, cookie).Code)
}

func TestProjectLFXSyncLeavesMaintainerEmailsAndFossaAlone(t *testing.T) {
	s, project, cookie := projectSyncTestServer(t, roleStaff)
	dbConn := s.store.DB()

	alice := model.Maintainer{Name: "Alice", Email: "EMAIL_MISSING", GitHubAccount: "alice-example"}
	require.NoError(t, dbConn.Create(&alice).Error)
	linkLegacyTeam(t, dbConn, project.ID, &alice)
	require.NoError(t, dbConn.Create(&model.MaintainerIdentityObservation{
		MaintainerID: &alice.ID, Source: "lfx", SourceRef: "github:alice-example", SourceUserID: "u-alice",
		Email: "alice@example.org", MatchStatus: "matched", Confidence: "exact", RawPayload: "{}", ObservedAt: time.Now().UTC(),
	}).Error)

	rec := postProjectLFXSync(s, project, cookie)
	require.Equal(t, http.StatusAccepted, rec.Code)
	var created lfxEnrichmentRun
	require.NoError(t, json.NewDecoder(rec.Body).Decode(&created))
	require.Eventually(t, func() bool {
		run, ok := s.lfxRuns.Get(created.ID)
		return ok && run.Status != lfxRunRunning
	}, 5*time.Second, 20*time.Millisecond)

	var got model.Maintainer
	require.NoError(t, dbConn.First(&got, alice.ID).Error)
	assert.Equal(t, "EMAIL_MISSING", got.Email, "the project sync must not write maintainer emails")

	count := func(action string) int64 {
		var n int64
		require.NoError(t, dbConn.Model(&model.AuditLog{}).Where("project_id = ? AND action = ?", project.ID, action).Count(&n).Error)
		return n
	}
	assert.EqualValues(t, 1, count("PROJECT_LFX_SYNC_STARTED"))
	assert.EqualValues(t, 1, count("PROJECT_LFX_SYNC_SUCCEEDED"))
	var fossaRows int64
	require.NoError(t, dbConn.Model(&model.AuditLog{}).Where("action LIKE ?", "%FOSSA%").Count(&fossaRows).Error)
	assert.Zero(t, fossaRows, "the project sync must not touch FOSSA onboarding")

	var started model.AuditLog
	require.NoError(t, dbConn.Where("action = ?", "PROJECT_LFX_SYNC_STARTED").First(&started).Error)
	assert.Contains(t, started.Metadata, `"trigger":"manual"`)

	at, status := s.lastProjectLFXSync(project.ID)
	require.NotNil(t, at)
	assert.Equal(t, "succeeded", status)
}

func TestLastProjectLFXSyncIsEmptyForNeverSyncedProject(t *testing.T) {
	s, project, _ := projectSyncTestServer(t, roleStaff)
	at, status := s.lastProjectLFXSync(project.ID)
	assert.Nil(t, at)
	assert.Empty(t, status)
}
