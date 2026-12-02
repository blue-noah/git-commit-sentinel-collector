// Package entity holds the telemetry event model and its validation rules,
// mirroring schema/telemetry-event.schema.json (ADR 0009).
package entity

import (
	"time"
	"uuid"
)

// SchemaVersion is the only event schema version accepted.
const SchemaVersion = 1

// Outcome is the result of one hook invocation.
type Outcome string

// Outcomes accepted by the schema.
const (
	OutcomePassed   Outcome = "passed"
	OutcomeWarned   Outcome = "warned"
	OutcomeRejected Outcome = "rejected"
)

// Level is the enforcement level of a finding.
type Level string

// Levels accepted by the schema.
const (
	LevelWarn  Level = "warn"
	LevelError Level = "error"
)

// RepoKind tells where the repository's origin lives.
type RepoKind string

// Repository kinds accepted by the schema.
const (
	RepoRemote   RepoKind = "remote"
	RepoPersonal RepoKind = "personal"
	RepoLocal    RepoKind = "local"
)

// Event is one validated hook invocation.
type Event struct {
	ID            uuid.UUID
	SchemaVersion int
	TS            time.Time
	Actor         Actor
	Repo          Repo
	Result        Result
	Tool          Tool
	Environment   Environment
}

// Actor identifies who committed and from which installation.
type Actor struct {
	Email          string
	InstallationID uuid.UUID
}

// Repo identifies the repository; Host and Path are set only for RepoRemote.
type Repo struct {
	Kind RepoKind
	Host string
	Path string
}

// Result is the outcome of the checks and the findings that produced it.
type Result struct {
	Outcome  Outcome
	Findings []Finding
}

// Finding is one rule that fired.
type Finding struct {
	Rule  string
	Level Level
}

// Tool is the producer of the event.
type Tool struct {
	Name    string
	Version string
}

// Environment describes the machine the producer ran on.
type Environment struct {
	GitVersion string
	OS         string
	Arch       string
}
