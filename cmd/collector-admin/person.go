package main

import (
	"context"
	"encoding/json/v2"
	"errors"
	"flag"
	"fmt"
	"io"
	"time"

	"github.com/blue-noah/git-commit-sentinel-collector/internal/adapter/keyfiles"
	"github.com/blue-noah/git-commit-sentinel-collector/internal/adapter/postgres"
	"github.com/blue-noah/git-commit-sentinel-collector/internal/usecase"
)

// pseudonymKeys implements usecase.PseudonymKeys from the registry and the key files.
type pseudonymKeys struct {
	admin postgres.Admin
	dir   keyfiles.Dir
}

func (p pseudonymKeys) UsableKids(ctx context.Context) ([]string, error) {
	return p.admin.UsablePseudonymKids(ctx)
}

func (p pseudonymKeys) Pseudonymize(kid, normalizedEmail string) (string, error) {
	ps, err := p.dir.Pseudonymizer(kid)
	if err != nil {
		return "", err
	}
	digest, _ := ps.Pseudonymize(normalizedEmail)
	return digest, nil
}

func personFlags(name string, args []string) (email string, yes bool, err error) {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	e := fs.String("email", "", "")
	y := fs.Bool("yes", false, "")
	if err := parse(fs, args); err != nil {
		return "", false, err
	}
	if *e == "" {
		return "", false, fmt.Errorf("%w: --email is required", errUsage)
	}
	return *e, *y, nil
}

func personData(e *env) usecase.PersonData {
	return usecase.PersonData{Keys: pseudonymKeys{admin: e.admin, dir: e.keys}, Store: e.admin}
}

type exportedFinding struct {
	Rule  string `json:"rule"`
	Level string `json:"level"`
}

type exportedEvent struct {
	Tenant         string            `json:"tenant"`
	EventID        string            `json:"event_id"`
	TS             time.Time         `json:"ts"`
	ReceivedAt     time.Time         `json:"received_at"`
	IdentityScheme string            `json:"identity_scheme"`
	RepoKind       string            `json:"repo_kind"`
	RepoHost       string            `json:"repo_host,omitempty"`
	RepoPath       string            `json:"repo_path,omitempty"`
	Outcome        string            `json:"outcome"`
	Tool           string            `json:"tool"`
	ToolVersion    string            `json:"tool_version"`
	GitVersion     string            `json:"git_version"`
	OS             string            `json:"os"`
	Arch           string            `json:"arch"`
	Findings       []exportedFinding `json:"findings"`
}

// personExport prints one JSON object per event (access request, GDPR art. 15).
func personExport(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	email, _, err := personFlags("person export", args)
	if err != nil {
		return err
	}
	e, done, err := open()
	if err != nil {
		return err
	}
	defer done()
	events, err := personData(e).Export(ctx, email)
	if err != nil {
		return err
	}
	for _, ev := range events {
		out := exportedEvent{
			Tenant: ev.Tenant, EventID: ev.ClientID, TS: ev.TS.UTC(), ReceivedAt: ev.ReceivedAt.UTC(), IdentityScheme: ev.Scheme,
			RepoKind: string(ev.Repo.Kind), RepoHost: ev.Repo.Host, RepoPath: ev.Repo.Path, Outcome: ev.Outcome,
			Tool: ev.Tool.Name, ToolVersion: ev.Tool.Version, GitVersion: ev.Environment.GitVersion,
			OS: ev.Environment.OS, Arch: ev.Environment.Arch, Findings: []exportedFinding{},
		}
		for _, f := range ev.Findings {
			out.Findings = append(out.Findings, exportedFinding{Rule: f.Rule, Level: string(f.Level)})
		}
		if err := json.MarshalWrite(stdout, out); err != nil {
			return err
		}
		fmt.Fprintln(stdout)
	}
	fmt.Fprintf(stderr, "%d events exported\n", len(events))
	return nil
}

// personDelete erases the events of a person (GDPR art. 17); --yes is required.
func personDelete(ctx context.Context, args []string, stdout, _ io.Writer) error {
	email, yes, err := personFlags("person delete", args)
	if err != nil {
		return err
	}
	if !yes {
		return fmt.Errorf("%w: deletion cannot be undone, add --yes", errUsage)
	}
	e, done, err := open()
	if err != nil {
		return err
	}
	defer done()
	n, err := personData(e).Delete(ctx, email)
	if errors.Is(err, usecase.ErrNoEmail) {
		return fmt.Errorf("%w: %w", errUsage, err)
	}
	if err != nil {
		return err
	}
	fmt.Fprintf(stdout, "deleted %d events\n", n)
	return nil
}

// keysRotate makes a new key active; the previous one becomes retired.
func keysRotate(ctx context.Context, args []string, stdout, _ io.Writer) error {
	fs := flag.NewFlagSet("keys rotate", flag.ContinueOnError)
	kind := fs.String("kind", "", "")
	if err := parse(fs, args); err != nil {
		return err
	}
	k := usecase.KeyKind(*kind)
	if k != usecase.PseudonymKey && k != usecase.SigningKey {
		return fmt.Errorf("%w: --kind must be pseudonym or signing", errUsage)
	}
	e, done, err := open()
	if err != nil {
		return err
	}
	defer done()
	kid, err := usecase.RotateKeys{Files: e.keys, Registry: postgres.KeyRegistry{DB: e.admin.DB}}.Execute(ctx, k)
	if err != nil {
		return err
	}
	fmt.Fprintf(stdout, "%s key %s is now active; back up %s\n", k, kid, e.cfg.KeysDir)
	if k == usecase.PseudonymKey {
		fmt.Fprintln(stdout, "copy the new key file to every instance, then restart them: they pseudonymize with the key loaded at startup")
	} else {
		fmt.Fprintln(stdout, "new tokens are signed with it; reissue the existing ones before revoking the old key")
	}
	return nil
}
