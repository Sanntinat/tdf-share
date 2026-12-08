// Package classify decides how sensitive a document is, so the share service
// can attach the right OpenTDF attributes before encrypting it.
//
// There are two kinds of classifiers: a deterministic rule engine that always
// runs, and an optional LLM. The LLM can only raise the level found by the
// rules, never lower it, so a prompt injection hidden in a document cannot
// make a file with credit card numbers look public.
package classify

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
)

// Level is the sensitivity of a document, ordered from least to most
// sensitive. It maps one to one to the values of the classification
// attribute in OpenTDF.
type Level int

// Sensitivity levels, from least to most sensitive.
const (
	Public Level = iota
	Internal
	Confidential
	Restricted
)

var levelNames = [...]string{"public", "internal", "confidential", "restricted"}

func (l Level) String() string {
	if l < Public || l > Restricted {
		return fmt.Sprintf("Level(%d)", int(l))
	}
	return levelNames[l]
}

// ParseLevel turns a level name into a Level. Matching ignores case and
// surrounding spaces.
func ParseLevel(s string) (Level, error) {
	i := slices.Index(levelNames[:], strings.ToLower(strings.TrimSpace(s)))
	if i < 0 {
		return 0, fmt.Errorf("unknown classification level %q", s)
	}
	return Level(i), nil
}

// MarshalJSON writes the level as its name.
func (l Level) MarshalJSON() ([]byte, error) {
	return json.Marshal(l.String())
}

// UnmarshalJSON reads a level written as its name.
func (l *Level) UnmarshalJSON(b []byte) error {
	var s string
	if err := json.Unmarshal(b, &s); err != nil {
		return err
	}
	v, err := ParseLevel(s)
	if err != nil {
		return err
	}
	*l = v
	return nil
}

// Document is the input to a classifier. Text is the extracted plain text;
// binary formats are handled by the caller.
type Document struct {
	Name string
	Text string
}

// Finding is one kind of sensitive data found in a document. Only the kind
// and the count are kept: the matched values themselves never leave the
// classifier, so they can't end up in logs or API responses.
type Finding struct {
	Kind  string `json:"kind"`
	Count int    `json:"count"`
}

// Result is what a classifier decided.
type Result struct {
	Level      Level     `json:"level"`
	Categories []string  `json:"categories"`
	Findings   []Finding `json:"findings"`
	Reason     string    `json:"reason"`
	// Source says which classifier produced the result, e.g. "rules" or
	// "rules+llm:ollama".
	Source string `json:"source"`
}

// Classifier assigns a sensitivity level to a document.
type Classifier interface {
	Classify(ctx context.Context, doc Document) (Result, error)
}
