package entity

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
)

// RedactEmail returns raw without actor.email, so the email is never stored
// (ADR 0008). ok is false when raw is not readable as a JSON object; the
// caller must then not store it.
func RedactEmail(raw []byte) (redacted []byte, ok bool) {
	var top map[string]jsontext.Value
	if err := json.Unmarshal(raw, &top); err != nil || top == nil {
		return nil, false
	}
	if actorRaw, found := top["actor"]; found && actorRaw.Kind() == '{' {
		// Decoding top already validated actorRaw, duplicate members included.
		var actor map[string]jsontext.Value
		_ = json.Unmarshal(actorRaw, &actor)
		delete(actor, "email")
		top["actor"] = mustMarshal(actor)
	}
	return mustMarshal(top), true
}

// mustMarshal encodes values that were just decoded and are therefore valid:
// encoding them cannot fail.
func mustMarshal(v map[string]jsontext.Value) jsontext.Value {
	b, _ := json.Marshal(v, json.Deterministic(true))
	return b
}
