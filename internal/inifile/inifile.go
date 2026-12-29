// Package inifile updates keys of one section of an INI file and leaves every
// other byte as it was.
//
// The files it edits (~/.aws/config, ~/.aws/credentials and
// ~/.alibabacloud/credentials) belong to the user. Parsing and re-rendering
// them with a general INI library flattens nested blocks such as "s3 =", strips
// quotes and moves comments, so the edit is done line by line instead.
package inifile

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strings"
)

// Pair is a key and the value to store under it.
type Pair struct {
	Key   string
	Value string
}

// SetFile reads the file at path and returns its contents with pairs set in
// section. An empty path or a missing file counts as an empty document. Nothing
// is written to disk.
func SetFile(path, section string, pairs []Pair) ([]byte, error) {
	var data []byte
	if path != "" {
		var err error

		data, err = os.ReadFile(path)
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return nil, fmt.Errorf("failed to read %s: %w", path, err)
		}
	}

	return Set(data, section, pairs)
}

// Set returns data with pairs set in section. Existing keys are replaced in
// place, missing ones are added at the end of the section, and a missing section
// is added at the end of the document.
func Set(data []byte, section string, pairs []Pair) ([]byte, error) {
	section = strings.TrimSpace(section)
	if section == "" || strings.ContainsAny(section, "[]\r\n") {
		return nil, fmt.Errorf("invalid section name %q", section)
	}

	for _, p := range pairs {
		// The value is left out of the message, it may be a secret.
		if strings.ContainsAny(p.Value, "\r\n") {
			return nil, fmt.Errorf("value of %s contains a line break", p.Key)
		}
	}

	eol := "\n"
	if strings.Contains(string(data), "\r\n") {
		eol = "\r\n"
	}

	e := editor{section: section, pairs: pairs, eol: eol, written: make([]bool, len(pairs)), insertAt: -1}
	for line := range strings.Lines(string(data)) {
		e.add(line)
	}

	return []byte(strings.Join(e.finish(), "")), nil
}

// editor copies a document line by line, rewriting the owned keys on the way.
type editor struct {
	section string
	pairs   []Pair
	eol     string

	out      []string
	written  []bool // per pair: already placed in out
	insertAt int    // index in out where missing keys go, -1 until the section is seen

	inSection bool // the current line is in the target section
	first     bool // it is the first section of that name
	hasKey    bool // a key was seen in the current section
	indent    int  // indentation of that key
	dropping  bool // that key was replaced, so its nested lines go too
}

func (e *editor) add(line string) {
	text := strings.TrimSpace(line)
	if text == "" || text[0] == '#' || text[0] == ';' {
		e.out = append(e.out, line)

		return
	}

	// A line indented deeper than the key above it continues that key's value.
	indent := len(line) - len(strings.TrimLeft(line, " \t"))
	if e.hasKey && indent > e.indent {
		if !e.dropping {
			e.keep(line)
		}

		return
	}

	e.dropping = false

	if name, ok := sectionName(text); ok {
		e.inSection = name == e.section
		e.first = e.inSection && e.insertAt < 0
		e.hasKey = false
		e.keep(line)

		return
	}

	e.hasKey, e.indent = true, indent

	i := -1
	if e.inSection {
		i = e.pairIndex(text)
	}

	if i < 0 {
		e.keep(line)

		return
	}

	// A repeated key is dropped, so a stale copy cannot win over the new value.
	e.dropping = true
	if !e.written[i] {
		e.written[i] = true
		e.keep(line[:indent] + e.render(e.pairs[i]))
	}
}

// keep appends line and moves the insertion point behind it when the line
// belongs to the target section.
func (e *editor) keep(line string) {
	e.out = append(e.out, line)
	if e.first {
		e.insertAt = len(e.out)
	}
}

// finish adds what was not found in the document and returns all lines.
func (e *editor) finish() []string {
	var missing []string
	for i, p := range e.pairs {
		if !e.written[i] {
			missing = append(missing, e.render(p))
		}
	}

	if n := len(e.out); n > 0 && !strings.HasSuffix(e.out[n-1], "\n") {
		e.out[n-1] += e.eol
	}

	if e.insertAt >= 0 {
		rest := e.out[e.insertAt:]

		return append(append(e.out[:e.insertAt:e.insertAt], missing...), rest...)
	}

	if n := len(e.out); n > 0 && strings.TrimSpace(e.out[n-1]) != "" {
		e.out = append(e.out, e.eol)
	}

	return append(append(e.out, "["+e.section+"]"+e.eol), missing...)
}

func (e *editor) render(p Pair) string {
	return p.Key + " = " + p.Value + e.eol
}

// pairIndex returns the index of the pair that text assigns, or -1.
func (e *editor) pairIndex(text string) int {
	end := strings.IndexAny(text, "=:")
	if end < 0 {
		return -1
	}

	key := strings.TrimSpace(text[:end])
	for i, p := range e.pairs {
		if strings.EqualFold(p.Key, key) {
			return i
		}
	}

	return -1
}

// sectionName returns the name in a "[name]" header line.
func sectionName(text string) (string, bool) {
	rest, ok := strings.CutPrefix(text, "[")
	if !ok {
		return "", false
	}

	name, _, ok := strings.Cut(rest, "]")

	return strings.TrimSpace(name), ok
}
