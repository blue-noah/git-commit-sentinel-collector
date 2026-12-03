// Command collector-admin manages tenants, tokens and keys of the collector
// (ADR 0005, ADR 0008). It reads the same COLLECTOR_* variables as the server.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"
	"text/tabwriter"
	"time"
	"uuid"

	"github.com/blue-noah/git-commit-sentinel-collector/internal/adapter/jwtauth"
	"github.com/blue-noah/git-commit-sentinel-collector/internal/adapter/keyfiles"
	"github.com/blue-noah/git-commit-sentinel-collector/internal/adapter/postgres"
	"github.com/blue-noah/git-commit-sentinel-collector/internal/adapter/system"
	"github.com/blue-noah/git-commit-sentinel-collector/internal/buildinfo"
	"github.com/blue-noah/git-commit-sentinel-collector/internal/config"
	"github.com/blue-noah/git-commit-sentinel-collector/internal/entity"
	"github.com/blue-noah/git-commit-sentinel-collector/internal/usecase"
)

const usage = `usage:
  collector-admin tenant add --slug SLUG --name NAME [--identity-mode hmac|clear|none]
  collector-admin tenant list
  collector-admin token issue --tenant SLUG [--source NAME] [--scope events:write|reports:read] [--valid-days 365] [--note TEXT]
  collector-admin token revoke --jti UUID
  collector-admin token list
  collector-admin keys init
  collector-admin keys rotate --kind pseudonym|signing
  collector-admin person export --email EMAIL [--reason TEXT]
  collector-admin person delete --email EMAIL --yes [--reason TEXT]
  collector-admin retention run
  collector-admin audit list [--days 30]
  collector-admin --version`

var errUsage = errors.New("invalid usage")

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	os.Exit(run(ctx, os.Args[1:], os.Stdout, os.Stderr))
}

func run(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	if len(args) == 1 && args[0] == "--version" {
		fmt.Fprintln(stdout, buildinfo.Current())
		return 0
	}
	if len(args) < 2 {
		fmt.Fprintln(stderr, usage)
		return 2
	}
	err := dispatch(ctx, args[0]+" "+args[1], args[2:], stdout, stderr)
	switch {
	case errors.Is(err, errUsage):
		fmt.Fprintln(stderr, err)
		fmt.Fprintln(stderr, usage)
		return 2
	case err != nil:
		fmt.Fprintln(stderr, "collector-admin:", err)
		return 1
	}
	return 0
}

type env struct {
	cfg   config.Config
	admin postgres.Admin
	keys  keyfiles.Dir
}

func open() (*env, func(), error) {
	cfg, err := config.FromOS()
	if err != nil {
		return nil, nil, fmt.Errorf("configuration:\n%w", err)
	}
	db, err := postgres.Open(cfg.DBDSN, 2)
	if err != nil {
		return nil, nil, err
	}
	e := &env{cfg: cfg, admin: postgres.Admin{Store: postgres.Store{DB: db, Breaker: postgres.NewBreaker()}}, keys: keyfiles.Dir(cfg.KeysDir)}
	return e, func() { db.Close() }, nil
}

func dispatch(ctx context.Context, command string, args []string, stdout, stderr io.Writer) error {
	handlers := map[string]func(context.Context, []string, io.Writer, io.Writer) error{
		"tenant add":    tenantAdd,
		"tenant list":   tenantList,
		"token issue":   tokenIssue,
		"token revoke":  tokenRevoke,
		"token list":    tokenList,
		"keys init":     keysInit,
		"keys rotate":   keysRotate,
		"person export": personExport,
		"person delete": personDelete,
		"retention run": retentionRun,
		"audit list":    auditList,
	}
	h, ok := handlers[command]
	if !ok {
		return fmt.Errorf("%w: unknown command %q", errUsage, command)
	}
	return h(ctx, args, stdout, stderr)
}

func parse(fs *flag.FlagSet, args []string) error {
	fs.SetOutput(io.Discard)
	if err := fs.Parse(args); err != nil {
		return fmt.Errorf("%w: %w", errUsage, err)
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("%w: unexpected argument %q", errUsage, fs.Arg(0))
	}
	return nil
}

func tenantAdd(ctx context.Context, args []string, stdout, _ io.Writer) error {
	fs := flag.NewFlagSet("tenant add", flag.ContinueOnError)
	slug := fs.String("slug", "", "")
	name := fs.String("name", "", "")
	mode := fs.String("identity-mode", string(entity.IdentityHMAC), "")
	if err := parse(fs, args); err != nil {
		return err
	}
	if !entity.ValidTenantSlug(*slug) || *name == "" {
		return fmt.Errorf("%w: --slug must match ^[a-z0-9-]{1,63}$ and --name is required", errUsage)
	}
	switch entity.IdentityMode(*mode) {
	case entity.IdentityHMAC, entity.IdentityClear, entity.IdentityNone:
	default:
		return fmt.Errorf("%w: --identity-mode must be hmac, clear or none", errUsage)
	}
	e, done, err := open()
	if err != nil {
		return err
	}
	defer done()
	t := entity.Tenant{ID: uuid.NewV7(), Slug: *slug, IdentityMode: entity.IdentityMode(*mode)}
	err = e.admin.CreateTenant(ctx, t, *name)
	if err == nil {
		fmt.Fprintf(stdout, "tenant %s created (identity mode %s)\n", t.Slug, t.IdentityMode)
	}
	return e.record(ctx, "tenant add", map[string]any{"tenant": t.Slug, "identity_mode": string(t.IdentityMode)}, err)
}

func tenantList(ctx context.Context, args []string, stdout, _ io.Writer) error {
	if err := parse(flag.NewFlagSet("tenant list", flag.ContinueOnError), args); err != nil {
		return err
	}
	e, done, err := open()
	if err != nil {
		return err
	}
	defer done()
	rows, err := e.admin.ListTenants(ctx)
	if err != nil {
		return err
	}
	w := tabwriter.NewWriter(stdout, 0, 4, 2, ' ', 0)
	fmt.Fprintln(w, "SLUG\tNAME\tIDENTITY MODE")
	for _, r := range rows {
		fmt.Fprintf(w, "%s\t%s\t%s\n", r.Slug, r.Name, r.IdentityMode)
	}
	return w.Flush()
}

func tokenIssue(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("token issue", flag.ContinueOnError)
	tenant := fs.String("tenant", "", "")
	source := fs.String("source", "", "")
	scope := fs.String("scope", usecase.ScopeEventsWrite, "")
	days := fs.Int("valid-days", 365, "")
	note := fs.String("note", "", "")
	if err := parse(fs, args); err != nil {
		return err
	}
	e, done, err := open()
	if err != nil {
		return err
	}
	defer done()
	issue := usecase.IssueToken{
		Registry: e.admin,
		Signer:   jwtauth.Signer{Keys: e.keys, Issuer: e.cfg.JWTIssuer, Audience: e.cfg.JWTAudience},
		Clock:    system.Clock{}, IDs: system.IDs{},
	}
	raw, t, err := issue.Execute(ctx, usecase.IssueTokenRequest{
		Tenant: *tenant, Source: *source, Scope: *scope, Validity: time.Duration(*days) * 24 * time.Hour, Note: *note,
	})
	if errors.Is(err, usecase.ErrInvalidTokenRequest) {
		return fmt.Errorf("%w: %w", errUsage, err)
	}
	detail := map[string]any{"tenant": *tenant, "scope": *scope, "source": *source, "valid_days": *days}
	if err != nil {
		return e.record(ctx, "token issue", detail, err)
	}
	fmt.Fprintf(stderr, "issued jti %s for %s (%s, %s), expires %s\n", t.JTI, t.Tenant, t.Scope, t.Source, t.ExpiresAt.Format(time.DateOnly))
	fmt.Fprintln(stdout, raw)
	detail["jti"], detail["kid"], detail["expires_at"] = t.JTI.String(), t.Kid, t.ExpiresAt.UTC().Format(time.RFC3339)
	return e.record(ctx, "token issue", detail, nil)
}

func tokenRevoke(ctx context.Context, args []string, stdout, _ io.Writer) error {
	fs := flag.NewFlagSet("token revoke", flag.ContinueOnError)
	jtiText := fs.String("jti", "", "")
	if err := parse(fs, args); err != nil {
		return err
	}
	jti, err := uuid.Parse(*jtiText)
	if err != nil {
		return fmt.Errorf("%w: --jti must be a UUID", errUsage)
	}
	e, done, err := open()
	if err != nil {
		return err
	}
	defer done()
	err = e.admin.RevokeToken(ctx, jti, time.Now())
	if err == nil {
		fmt.Fprintf(stdout, "token %s revoked\n", jti)
	}
	return e.record(ctx, "token revoke", map[string]any{"jti": jti.String()}, err)
}

func tokenList(ctx context.Context, args []string, stdout, _ io.Writer) error {
	if err := parse(flag.NewFlagSet("token list", flag.ContinueOnError), args); err != nil {
		return err
	}
	e, done, err := open()
	if err != nil {
		return err
	}
	defer done()
	tokens, err := e.admin.ListTokens(ctx)
	if err != nil {
		return err
	}
	w := tabwriter.NewWriter(stdout, 0, 4, 2, ' ', 0)
	fmt.Fprintln(w, "JTI\tTENANT\tSCOPE\tSOURCE\tKID\tEXPIRES\tREVOKED\tNOTE")
	for _, t := range tokens {
		revoked := "-"
		if t.RevokedAt != nil {
			revoked = t.RevokedAt.Format(time.DateOnly)
		}
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\n", t.JTI, t.Tenant, t.Scope, t.Source, t.Kid, t.ExpiresAt.Format(time.DateOnly), revoked, t.Note)
	}
	return w.Flush()
}

func keysInit(ctx context.Context, args []string, stdout, _ io.Writer) error {
	if err := parse(flag.NewFlagSet("keys init", flag.ContinueOnError), args); err != nil {
		return err
	}
	e, done, err := open()
	if err != nil {
		return err
	}
	defer done()
	b := usecase.BootstrapKeys{Files: e.keys, Registry: postgres.KeyRegistry{DB: e.admin.DB}}
	detail := map[string]any{}
	for _, kind := range []usecase.KeyKind{usecase.PseudonymKey, usecase.SigningKey} {
		kid, event, err := b.Execute(ctx, kind)
		if err != nil {
			return e.record(ctx, "keys init", detail, fmt.Errorf("%s keys: %w", kind, err))
		}
		detail[string(kind)] = map[string]any{"kid": kid, "event": string(event)}
		fmt.Fprintf(stdout, "%s key %s: %s\n", kind, kid, event)
		if event == usecase.KeyGenerated {
			fmt.Fprintf(stdout, "  back up %s now: it is not in database backups\n", e.cfg.KeysDir)
		}
	}
	return e.record(ctx, "keys init", detail, nil)
}

func retentionRun(ctx context.Context, args []string, stdout, _ io.Writer) error {
	if err := parse(flag.NewFlagSet("retention run", flag.ContinueOnError), args); err != nil {
		return err
	}
	e, done, err := open()
	if err != nil {
		return err
	}
	defer done()
	report, err := usecase.ApplyRetention{Store: postgres.Retention{DB: e.admin.DB}, Clock: system.Clock{}}.Execute(ctx)
	detail := map[string]any{"skipped": report.Skipped, "events_deleted": report.Events, "rejected_deleted": report.Rejected}
	switch {
	case err != nil:
	case report.Skipped:
		fmt.Fprintln(stdout, "skipped: another instance is running retention")
	default:
		fmt.Fprintf(stdout, "deleted %d events and %d rejected events\n", report.Events, report.Rejected)
	}
	return e.record(ctx, "retention run", detail, err)
}
