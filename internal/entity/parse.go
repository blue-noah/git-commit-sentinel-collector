package entity

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"regexp"
	"strings"
	"time"
	"uuid"
)

// Patterns of the schema, checked against it by the contract test.
var (
	uuidV7Pattern    = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-7[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)
	repoHostPattern  = regexp.MustCompile(`^[a-z0-9.-]+$`)
	repoPathPattern  = regexp.MustCompile(`^[a-z0-9._-]+(/[a-z0-9._-]+)*$`)
	toolNamePattern  = regexp.MustCompile(`^[a-z0-9-]+$`)
	strictDecodeOpts = json.RejectUnknownMembers(true)
)

// SplitBatch splits a request body into its raw events. It fails only when
// the body is not a JSON array; each element is validated by ParseEvent.
func SplitBatch(body []byte) ([]jsontext.Value, error) {
	if jsontext.Value(body).Kind() != '[' {
		return nil, fmt.Errorf("%w: not a JSON array", ErrUndecodableBody)
	}
	var raws []jsontext.Value
	if err := json.Unmarshal(body, &raws); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrUndecodableBody, err)
	}
	return raws, nil
}

// ParseEvent decodes and validates one raw event.
func ParseEvent(raw []byte) (Event, error) {
	var w wireEvent
	if err := json.Unmarshal(raw, &w, strictDecodeOpts); err != nil {
		return Event{}, fmt.Errorf("%w: %w", ErrInvalidEvent, err)
	}
	return w.toEvent()
}

type wireEvent struct {
	SchemaVersion *int             `json:"schema_version"`
	EventID       *string          `json:"event_id"`
	TS            *string          `json:"ts"`
	Actor         *wireActor       `json:"actor"`
	Repo          *wireRepo        `json:"repo"`
	Result        *wireResult      `json:"result"`
	Tool          *wireTool        `json:"tool"`
	Environment   *wireEnvironment `json:"environment"`
}

type wireActor struct {
	Email          *string `json:"email"`
	InstallationID *string `json:"installation_id"`
}

type wireRepo struct {
	Kind *string `json:"kind"`
	Host *string `json:"host"`
	Path *string `json:"path"`
}

type wireResult struct {
	Outcome  *string        `json:"outcome"`
	Findings *[]wireFinding `json:"findings"`
}

type wireFinding struct {
	Rule  *string `json:"rule"`
	Level *string `json:"level"`
}

type wireTool struct {
	Name    *string `json:"name"`
	Version *string `json:"version"`
}

type wireEnvironment struct {
	GitVersion *string `json:"git_version"`
	OS         *string `json:"os"`
	Arch       *string `json:"arch"`
}

func (w wireEvent) toEvent() (Event, error) {
	if w.SchemaVersion == nil {
		return Event{}, invalid("schema_version", "required")
	}
	if *w.SchemaVersion != SchemaVersion {
		return Event{}, invalid("schema_version", fmt.Sprintf("must be %d", SchemaVersion))
	}
	id, err := uuidV7("event_id", w.EventID)
	if err != nil {
		return Event{}, err
	}
	ts, err := timestamp(w.TS)
	if err != nil {
		return Event{}, err
	}
	actor, err := w.Actor.toActor()
	if err != nil {
		return Event{}, err
	}
	repo, err := w.Repo.toRepo()
	if err != nil {
		return Event{}, err
	}
	result, err := w.Result.toResult()
	if err != nil {
		return Event{}, err
	}
	tool, err := w.Tool.toTool()
	if err != nil {
		return Event{}, err
	}
	env, err := w.Environment.toEnvironment()
	if err != nil {
		return Event{}, err
	}
	return Event{
		ID:            id,
		SchemaVersion: *w.SchemaVersion,
		TS:            ts,
		Actor:         actor,
		Repo:          repo,
		Result:        result,
		Tool:          tool,
		Environment:   env,
	}, nil
}

func (w *wireActor) toActor() (Actor, error) {
	if w == nil {
		return Actor{}, invalid("actor", "required")
	}
	email, err := nonEmpty("actor.email", w.Email)
	if err != nil {
		return Actor{}, err
	}
	installation, err := uuidV7("actor.installation_id", w.InstallationID)
	if err != nil {
		return Actor{}, err
	}
	return Actor{Email: email, InstallationID: installation}, nil
}

func (w *wireRepo) toRepo() (Repo, error) {
	if w == nil {
		return Repo{}, invalid("repo", "required")
	}
	if w.Kind == nil {
		return Repo{}, invalid("repo.kind", "required")
	}
	switch kind := RepoKind(*w.Kind); kind {
	case RepoRemote:
		host, err := matching("repo.host", w.Host, repoHostPattern)
		if err != nil {
			return Repo{}, err
		}
		path, err := matching("repo.path", w.Path, repoPathPattern)
		if err != nil {
			return Repo{}, err
		}
		return Repo{Kind: kind, Host: host, Path: path}, nil
	case RepoPersonal, RepoLocal:
		if w.Host != nil || w.Path != nil {
			return Repo{}, invalid("repo", "host and path are allowed only for kind remote")
		}
		return Repo{Kind: kind}, nil
	default:
		return Repo{}, invalid("repo.kind", "unknown value")
	}
}

func (w *wireResult) toResult() (Result, error) {
	if w == nil {
		return Result{}, invalid("result", "required")
	}
	if w.Outcome == nil {
		return Result{}, invalid("result.outcome", "required")
	}
	outcome := Outcome(*w.Outcome)
	switch outcome {
	case OutcomePassed, OutcomeWarned, OutcomeRejected:
	default:
		return Result{}, invalid("result.outcome", "unknown value")
	}
	if w.Findings == nil {
		return Result{}, invalid("result.findings", "required")
	}
	findings := make([]Finding, 0, len(*w.Findings))
	for _, f := range *w.Findings {
		finding, err := f.toFinding()
		if err != nil {
			return Result{}, err
		}
		findings = append(findings, finding)
	}
	return Result{Outcome: outcome, Findings: findings}, nil
}

func (w wireFinding) toFinding() (Finding, error) {
	rule, err := nonEmpty("result.findings.rule", w.Rule)
	if err != nil {
		return Finding{}, err
	}
	if w.Level == nil {
		return Finding{}, invalid("result.findings.level", "required")
	}
	switch level := Level(*w.Level); level {
	case LevelWarn, LevelError:
		return Finding{Rule: rule, Level: level}, nil
	default:
		return Finding{}, invalid("result.findings.level", "unknown value")
	}
}

func (w *wireTool) toTool() (Tool, error) {
	if w == nil {
		return Tool{}, invalid("tool", "required")
	}
	name, err := matching("tool.name", w.Name, toolNamePattern)
	if err != nil {
		return Tool{}, err
	}
	version, err := nonEmpty("tool.version", w.Version)
	if err != nil {
		return Tool{}, err
	}
	return Tool{Name: name, Version: version}, nil
}

func (w *wireEnvironment) toEnvironment() (Environment, error) {
	if w == nil {
		return Environment{}, invalid("environment", "required")
	}
	gitVersion, err := nonEmpty("environment.git_version", w.GitVersion)
	if err != nil {
		return Environment{}, err
	}
	osName, err := nonEmpty("environment.os", w.OS)
	if err != nil {
		return Environment{}, err
	}
	arch, err := nonEmpty("environment.arch", w.Arch)
	if err != nil {
		return Environment{}, err
	}
	return Environment{GitVersion: gitVersion, OS: osName, Arch: arch}, nil
}

func nonEmpty(field string, v *string) (string, error) {
	if v == nil {
		return "", invalid(field, "required")
	}
	if *v == "" {
		return "", invalid(field, "must not be empty")
	}
	// PostgreSQL text and jsonb cannot hold U+0000: such an event could
	// never be stored and would fail its batch on every retry.
	if strings.ContainsRune(*v, 0) {
		return "", invalid(field, "must not contain U+0000")
	}
	return *v, nil
}

func matching(field string, v *string, pattern *regexp.Regexp) (string, error) {
	if v == nil {
		return "", invalid(field, "required")
	}
	if !pattern.MatchString(*v) {
		return "", invalid(field, "does not match "+pattern.String())
	}
	return *v, nil
}

func uuidV7(field string, v *string) (uuid.UUID, error) {
	s, err := matching(field, v, uuidV7Pattern)
	if err != nil {
		return uuid.UUID{}, err
	}
	return uuid.MustParse(s), nil
}

func timestamp(v *string) (time.Time, error) {
	if v == nil {
		return time.Time{}, invalid("ts", "required")
	}
	ts, err := time.Parse(time.RFC3339Nano, *v)
	if err != nil {
		return time.Time{}, invalid("ts", "not an RFC 3339 date-time")
	}
	return ts.UTC(), nil
}
