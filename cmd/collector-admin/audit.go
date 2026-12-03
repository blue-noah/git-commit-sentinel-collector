package main

import (
	"context"
	"encoding/json/v2"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/user"
	"text/tabwriter"
	"time"
	"uuid"

	"github.com/blue-noah/git-commit-sentinel-collector/internal/adapter/postgres"
)

// auditTimeout bounds the audit write, which runs even after an interrupt.
const auditTimeout = 10 * time.Second

// actor names who ran the command: COLLECTOR_ADMIN_ACTOR when set (e.g. the
// operator behind `podman exec`), otherwise the OS user and host.
func actor() string {
	if a := os.Getenv("COLLECTOR_ADMIN_ACTOR"); a != "" {
		return a
	}
	name := "unknown"
	if u, err := user.Current(); err == nil && u.Username != "" {
		name = u.Username
	}
	host, err := os.Hostname()
	if err != nil || host == "" {
		return name
	}
	return name + "@" + host
}

// record appends the outcome of command to the audit (ADR 0024) and returns
// actionErr. detail must never hold an email address or a token. When the
// action succeeded but the audit write fails, the command fails too: the
// operator has to know the record is missing.
func (e *env) record(ctx context.Context, command string, detail map[string]any, actionErr error) error {
	if detail == nil {
		detail = map[string]any{}
	}
	entry := postgres.AuditEntry{ID: uuid.NewV7(), At: time.Now(), Actor: actor(), Command: command, Outcome: "ok", Detail: detail}
	if actionErr != nil {
		entry.Outcome = "failed"
		detail["error"] = actionErr.Error()
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), auditTimeout)
	defer cancel()
	if err := e.admin.RecordAudit(ctx, entry); err != nil {
		if actionErr != nil {
			return errors.Join(actionErr, fmt.Errorf("the audit entry was not recorded: %w", err))
		}
		return fmt.Errorf("%s done, but the audit entry was not recorded: %w", command, err)
	}
	return actionErr
}

func auditList(ctx context.Context, args []string, stdout, _ io.Writer) error {
	fs := flag.NewFlagSet("audit list", flag.ContinueOnError)
	days := fs.Int("days", 30, "")
	if err := parse(fs, args); err != nil {
		return err
	}
	if *days < 1 {
		return fmt.Errorf("%w: --days must be at least 1", errUsage)
	}
	e, done, err := open()
	if err != nil {
		return err
	}
	defer done()
	entries, err := e.admin.ListAudit(ctx, time.Now().Add(-time.Duration(*days)*24*time.Hour))
	if err != nil {
		return err
	}
	w := tabwriter.NewWriter(stdout, 0, 4, 2, ' ', 0)
	fmt.Fprintln(w, "AT\tACTOR\tCOMMAND\tOUTCOME\tDETAIL")
	for _, a := range entries {
		detail, _ := json.Marshal(a.Detail, json.Deterministic(true))
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\n", a.At.Local().Format(time.DateTime), a.Actor, a.Command, a.Outcome, detail)
	}
	return w.Flush()
}
