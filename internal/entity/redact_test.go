package entity

import (
	"strings"
	"testing"
)

func TestRedactEmail(t *testing.T) {
	cases := []struct {
		name   string
		raw    string
		want   string
		wantOK bool
	}{
		{"given an event with an email when redacting then only the email is removed",
			`{"b":[1, 2.50],"actor":{"email":"dev@example.com","installation_id":"x"},"a":"z"}`,
			`{"a":"z","actor":{"installation_id":"x"},"b":[1,2.50]}`, true},
		{"given an event without actor when redacting then it is kept",
			`{"tool":{"name":"x"}}`, `{"tool":{"name":"x"}}`, true},
		{"given an actor that is not an object when redacting then it is kept",
			`{"actor":"dev@example.com"}`, `{"actor":"dev@example.com"}`, true},
		{"given a json array when redacting then it is not readable", `[{"actor":{}}]`, "", false},
		{"given json null when redacting then it is not readable", `null`, "", false},
		{"given broken json when redacting then it is not readable", `{"actor":`, "", false},
		{"given duplicate members when redacting then it is not readable", `{"a":1,"a":2}`, "", false},
		{"given an actor with duplicate members when redacting then it is not readable",
			`{"actor":{"email":"x","email":"y"}}`, "", false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, ok := RedactEmail([]byte(c.raw))
			if ok != c.wantOK || string(got) != c.want {
				t.Errorf("RedactEmail() = %s, %v; want %s, %v", got, ok, c.want, c.wantOK)
			}
		})
	}
}

func FuzzRedactEmail(f *testing.F) {
	f.Add([]byte(`{"actor":{"email":"dev@example.com"}}`))
	f.Add([]byte(`{"actor":{"email":"a","x":{"email":"b"}}}`))
	f.Fuzz(func(t *testing.T, raw []byte) {
		got, ok := RedactEmail(raw)
		if !ok {
			return
		}
		again, ok := RedactEmail(got)
		if !ok || string(again) != string(got) {
			t.Fatalf("RedactEmail is not idempotent: %s -> %s", got, again)
		}
		if strings.Contains(string(got), `"actor":{"email"`) {
			t.Fatalf("email kept in %s", got)
		}
	})
}
