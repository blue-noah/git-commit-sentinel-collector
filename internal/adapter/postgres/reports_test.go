package postgres

import (
	"context"
	"fmt"
	"slices"
	"testing"
	"time"
	"uuid"

	"github.com/blue-noah/git-commit-sentinel-collector/internal/entity"
	"github.com/blue-noah/git-commit-sentinel-collector/internal/usecase"
)

// reportEvent is a stored event with the fields the reports read.
func reportEvent(n int, ts time.Time, source string, repo entity.Repo, outcome entity.Outcome, findings ...entity.Finding) usecase.StoredEvent {
	e := storedEvent(fmt.Sprintf("0193a5b0-0000-7000-8000-%012d", n), fmt.Sprintf("0193a5b0-0000-7000-9000-%012d", n), findings...)
	e.Event.TS, e.Event.Tool.Name, e.Event.Repo, e.Event.Result.Outcome = ts, source, repo, outcome
	return e
}

var (
	repoA    = entity.Repo{Kind: entity.RepoRemote, Host: "github.com", Path: "blue-noah/a"}
	repoB    = entity.Repo{Kind: entity.RepoRemote, Host: "bitbucket.example.com", Path: "team/b"}
	personal = entity.Repo{Kind: entity.RepoPersonal}
	typeErr  = entity.Finding{Rule: "type", Level: entity.LevelError}
	periodW  = entity.Finding{Rule: "description-period", Level: entity.LevelWarn}
)

func saveEvents(t *testing.T, events ...usecase.StoredEvent) {
	t.Helper()
	if _, err := newStore().SaveBatch(context.Background(), usecase.Batch{TenantID: testTenantID, Events: events}); err != nil {
		t.Fatal(err)
	}
}

func TestReportsSummary(t *testing.T) {
	ctx := context.Background()
	gcs, sr := "git-commit-sentinel", "scriptrunner-commit-check"
	seed := func(t *testing.T) {
		t.Helper()
		requireDB(t)
		seedTenant(t)
		saveEvents(t,
			reportEvent(1, testNow.Add(-1*time.Hour), gcs, repoA, entity.OutcomeRejected, typeErr, periodW),
			reportEvent(2, testNow.Add(-2*time.Hour), gcs, repoA, entity.OutcomeWarned, periodW),
			reportEvent(3, testNow.Add(-3*time.Hour), gcs, repoB, entity.OutcomePassed),
			reportEvent(4, testNow.Add(-4*time.Hour), gcs, personal, entity.OutcomeWarned, periodW),
			reportEvent(5, testNow.Add(-5*time.Hour), sr, repoB, entity.OutcomeRejected, typeErr),
			reportEvent(6, testNow.Add(-10*24*time.Hour), gcs, repoB, entity.OutcomeRejected, typeErr),
		)
	}
	since := testNow.Add(-7 * 24 * time.Hour)
	t.Run("given events of two sources when summarizing a week of every source then all figures cover the week only", func(t *testing.T) {
		seed(t)
		s, err := Reports{DB: reportsDB}.Summary(ctx, usecase.SummaryQuery{TenantID: testTenantID, Since: since})
		if err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(s.Sources, []string{gcs, sr}) {
			t.Errorf("sources %v", s.Sources)
		}
		if s.Outcomes[entity.OutcomePassed] != 1 || s.Outcomes[entity.OutcomeWarned] != 2 || s.Outcomes[entity.OutcomeRejected] != 2 {
			t.Errorf("outcomes %v", s.Outcomes)
		}
		wantRules := []usecase.RuleCount{{Rule: "description-period", Warn: 3}, {Rule: "type", Error: 2}}
		if !slices.Equal(s.Rules, wantRules) {
			t.Errorf("rules %+v", s.Rules)
		}
		wantRepos := []usecase.RepoCount{
			{Repo: repoA, Commits: 2, Warned: 1, Rejected: 1},
			{Repo: repoB, Commits: 2, Rejected: 1},
			{Repo: personal, Commits: 1, Warned: 1},
		}
		if !slices.Equal(s.Repos, wantRepos) {
			t.Errorf("repos %+v", s.Repos)
		}
		if len(s.Recent) != 5 || s.Recent[0].ID != uuid.MustParse("0193a5b0-0000-7000-8000-000000000001") || s.Recent[4].Source != sr {
			t.Fatalf("recent %+v", s.Recent)
		}
		first := s.Recent[0]
		if first.TenantID != testTenantID || first.Outcome != entity.OutcomeRejected || first.Repo != repoA ||
			!slices.Equal(first.Findings, []entity.Finding{periodW, typeErr}) || first.ToolVersion != "1.4.0" || !first.TS.Equal(testNow.Add(-time.Hour)) {
			t.Errorf("first recent %+v", first)
		}
		if s.Recent[2].Findings != nil {
			t.Errorf("a passed commit has findings %+v", s.Recent[2].Findings)
		}
	})
	t.Run("given a source when summarizing then other sources are left out except from the list of sources", func(t *testing.T) {
		seed(t)
		s, err := Reports{DB: reportsDB}.Summary(ctx, usecase.SummaryQuery{TenantID: testTenantID, Since: since, Source: sr})
		if err != nil {
			t.Fatal(err)
		}
		if len(s.Sources) != 2 || s.Outcomes[entity.OutcomeRejected] != 1 || len(s.Outcomes) != 1 || len(s.Recent) != 1 ||
			!slices.Equal(s.Rules, []usecase.RuleCount{{Rule: "type", Error: 1}}) {
			t.Errorf("summary %+v", s)
		}
	})
	t.Run("given more repositories than listed when summarizing then the top ones are kept", func(t *testing.T) {
		requireDB(t)
		seedTenant(t)
		var events []usecase.StoredEvent
		for i := range usecase.TopRepos + 3 {
			repo := entity.Repo{Kind: entity.RepoRemote, Host: "github.com", Path: fmt.Sprintf("org/r%02d", i)}
			events = append(events, reportEvent(100+i, testNow.Add(-time.Hour), gcs, repo, entity.OutcomePassed))
		}
		saveEvents(t, events...)
		s, err := Reports{DB: reportsDB}.Summary(ctx, usecase.SummaryQuery{TenantID: testTenantID, Since: since})
		if err != nil || len(s.Repos) != usecase.TopRepos || s.Repos[0].Repo.Path != "org/r00" {
			t.Errorf("repos %+v, %v", s.Repos, err)
		}
	})
	t.Run("given a cancelled context when summarizing then it fails", func(t *testing.T) {
		requireDB(t)
		cancelled, cancel := context.WithCancel(ctx)
		cancel()
		if _, err := (Reports{DB: reportsDB}).Summary(cancelled, usecase.SummaryQuery{TenantID: testTenantID, Since: since}); err == nil {
			t.Error("no error")
		}
	})
}

func TestCommitsByID(t *testing.T) {
	t.Run("given notified ids when reading them for a tenant then only that tenant's commits come back, oldest first", func(t *testing.T) {
		requireDB(t)
		seedTenant(t)
		saveEvents(t,
			reportEvent(1, testNow.Add(-time.Minute), "git-commit-sentinel", repoA, entity.OutcomePassed),
			reportEvent(2, testNow.Add(-2*time.Minute), "git-commit-sentinel", repoA, entity.OutcomePassed),
		)
		ids := []uuid.UUID{uuid.MustParse("0193a5b0-0000-7000-8000-000000000001"), uuid.MustParse("0193a5b0-0000-7000-8000-000000000002")}
		got, err := Reports{DB: reportsDB}.CommitsByID(context.Background(), ids, []uuid.UUID{testTenantID})
		if err != nil || len(got) != 2 || got[0].ID != ids[1] {
			t.Errorf("CommitsByID() = %+v, %v", got, err)
		}
		other, err := Reports{DB: reportsDB}.CommitsByID(context.Background(), ids, []uuid.UUID{uuid.MustParse("0193a5b0-0000-7000-8000-0000000000ff")})
		if err != nil || len(other) != 0 {
			t.Errorf("other tenant got %+v, %v", other, err)
		}
	})
}

func TestEventFeed(t *testing.T) {
	t.Run("given a subscriber when a large batch and its duplicates are stored then every new event is published once", func(t *testing.T) {
		requireDB(t)
		seedTenant(t)
		feed := &usecase.Feed{}
		sub, err := feed.Subscribe(testTenantID, "")
		if err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan struct{})
		go func() {
			EventFeed{Reports: Reports{DB: reportsDB}, Feed: feed}.Run(ctx, reportsDSN, func(err error) { t.Log(err) })
			close(done)
		}()
		defer func() { cancel(); <-done }()
		// The listener connects asynchronously: store until the first event arrives.
		const n = 450 // three notification chunks
		var events []usecase.StoredEvent
		for i := range n {
			events = append(events, reportEvent(1000+i, testNow.Add(-time.Duration(i)*time.Second), "git-commit-sentinel", repoA, entity.OutcomePassed))
		}
		deadline := time.After(10 * time.Second)
		probe := 0
	waitListening:
		for {
			probe++
			saveEvents(t, reportEvent(5000+probe, testNow, "git-commit-sentinel", repoA, entity.OutcomePassed))
			select {
			case <-sub.C:
				break waitListening
			case <-time.After(200 * time.Millisecond):
			case <-deadline:
				t.Fatal("no notification within 10s")
			}
		}
		saveEvents(t, events...)
		saveEvents(t, events[:10]...) // duplicates: nothing inserted, nothing notified
		seen := map[uuid.UUID]bool{}
		for len(seen) < n {
			select {
			case m := <-sub.C:
				if m.Resync || m.Commit.TenantID != testTenantID {
					t.Fatalf("unexpected message %+v", m)
				}
				if m.Commit.ID.String() < "0193a5b0-0000-7000-8000-000000005000" {
					if seen[m.Commit.ID] {
						t.Fatalf("commit %s published twice", m.Commit.ID)
					}
					seen[m.Commit.ID] = true
				}
			case <-deadline:
				t.Fatalf("got %d of %d commits", len(seen), n)
			}
		}
	})
	t.Run("given no subscriber when events are stored then nothing is read", func(t *testing.T) {
		if err := (EventFeed{Feed: &usecase.Feed{}}).deliver(context.Background(), "not-a-uuid"); err != nil {
			t.Errorf("deliver() = %v", err)
		}
	})
	t.Run("given a malformed notification when delivering then it fails", func(t *testing.T) {
		feed := &usecase.Feed{}
		if _, err := feed.Subscribe(testTenantID, ""); err != nil {
			t.Fatal(err)
		}
		if err := (EventFeed{Feed: feed}).deliver(context.Background(), "not-a-uuid"); err == nil {
			t.Error("no error")
		}
	})
}
