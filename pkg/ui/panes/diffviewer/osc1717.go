package diffviewer

import (
	"slices"
	"strconv"
	"strings"

	"github.com/robinovitch61/viewport/viewport/item"
)

// OSC 1717 diff line metadata (https://github.com/stefanhaller/diff-line-metadata-spec).
// Delta >= 0.20 emits it when OSC1717=V1 is set; older versions ignore the variable.

const (
	osc1717Prefix         = "\x1b]1717;"
	osc1717Term           = "\x1b\\"
	osc1717Handshake      = osc1717Prefix + "1" + osc1717Term
	osc1717Version        = "1"
	osc1717VersionField   = 0
	osc1717TypeField      = 1
	osc1717NewLineField   = 2
	osc1717OldLineField   = 3
	osc1717FileField      = 4
	osc1717NumFields      = 5
	osc1717KindDeleted    = 'd'
	osc1717KindContext    = 'c'
	osc1717KindAdded      = 'a'
	osc1717KindFileHeader = 'f'
	osc1717KindHunkHeader = 'h'
)

// oscRecord says which diff line a row shows.
// Kind is c (context), a (added), d (deleted), f (file header) or h (hunk header).
type oscRecord struct {
	Kind    byte
	NewLine int
	OldLine int
	File    string
}

// parseDeltaOutput splits delta's output into rows. When it starts with the
// OSC 1717 handshake (a prefix of the first row, not a row of its own), each
// row's records are parsed and stripped from its text.
func parseDeltaOutput(out string) []diffLine {
	rest, ok := strings.CutPrefix(out, osc1717Handshake)
	if !ok {
		return stringToDiffLines(out)
	}
	rows := strings.Split(rest, "\n")
	lines := make([]diffLine, len(rows))
	for i, row := range rows {
		text, records := parseOSCRecords(row)
		lines[i] = diffLine{item: item.NewItem(text), records: records}
	}
	return lines
}

// parseOSCRecords removes the OSC 1717 sequences from a row and returns them.
func parseOSCRecords(row string) (string, []oscRecord) {
	if !strings.Contains(row, osc1717Prefix) {
		return row, nil
	}
	var records []oscRecord
	var b strings.Builder
	for {
		before, after, ok := strings.Cut(row, osc1717Prefix)
		if !ok {
			break
		}
		oscRecord, diffLine, ok := strings.Cut(after, osc1717Term)
		if !ok {
			break // unterminated: kept as text
		}
		b.WriteString(before)
		if r, ok := parseOSCRecord(oscRecord); ok {
			records = append(records, r)
		}
		row = diffLine
	}
	b.WriteString(row)
	return b.String(), records
}

// parseOSCRecord parses "<version>;<type>;<new>;<old>;<file>".
func parseOSCRecord(body string) (oscRecord, bool) {
	fields := strings.SplitN(body, ";", osc1717NumFields)
	if len(fields) != osc1717NumFields || fields[osc1717VersionField] != osc1717Version ||
		len(fields[osc1717TypeField]) != 1 ||
		!strings.Contains("cadfh", fields[osc1717TypeField]) {
		return oscRecord{}, false
	}
	newLine, _ := strconv.Atoi(fields[osc1717NewLineField])
	oldLine, _ := strconv.Atoi(fields[osc1717OldLineField])
	r := oscRecord{
		Kind:    fields[osc1717TypeField][0],
		NewLine: newLine,
		OldLine: oldLine,
		File:    unquote(fields[osc1717FileField]),
	}
	return r, true
}

// unquote undoes git's quoting of unusual file names (\303\244 for ä), which delta copies,
// with the quotes for a renamed file and without them otherwise. Invalid escapes stay as is.
func unquote(file string) string {
	if !strings.Contains(file, `\`) {
		return file
	}
	quoted := file
	if !strings.HasPrefix(file, `"`) {
		quoted = `"` + file + `"`
	}
	if name, err := strconv.Unquote(quoted); err == nil {
		return name
	}
	return file
}

// firstOSCRecord returns the first record at or below row.
func firstOSCRecord(lines []diffLine, row int) (oscRecord, bool) {
	for i := max(row, 0); i < len(lines); i++ {
		if len(lines[i].records) > 0 {
			return lines[i].records[0], true
		}
	}
	return oscRecord{}, false
}

// newSide returns the row's record for the new file. A side-by-side row pairs a
// deleted line (d, which keeps the block's start as its new line) with the added
// line next to it, so the added one says where the row is.
func newSide(records []oscRecord) oscRecord {
	for _, r := range records {
		if r.Kind != 'd' {
			return r
		}
	}
	return records[0]
}

// editorLine is the new-file line to open the editor at: the line itself for c/a,
// the new-file position for d, the hunk start for h, and 0 (none) for f.
func editorLine(r oscRecord) int {
	if r.Kind == 'f' {
		return 0
	}
	return r.NewLine
}

// findOSCRecord returns the first row showing the same diff line as want, or -1.
func findOSCRecord(lines []diffLine, want oscRecord) int {
	return slices.IndexFunc(lines, func(l diffLine) bool { return l.showsOSCRecord(want) })
}

// showsOSCRecord reports whether the row shows the same diff line as want.
func (o diffLine) showsOSCRecord(want oscRecord) bool {
	return slices.ContainsFunc(o.records, func(r oscRecord) bool { return sameLine(r, want) })
}

// sameLine reports whether r is the same diff line as want: in the same file, d by old line,
// c and a by new line, f and h by kind and new line.
func sameLine(r, want oscRecord) bool {
	if r.File != want.File {
		return false
	}
	switch want.Kind {
	case osc1717KindDeleted:
		return r.Kind == osc1717KindDeleted && r.OldLine == want.OldLine
	case osc1717KindContext, osc1717KindAdded:
		return (r.Kind == osc1717KindContext || r.Kind == osc1717KindAdded) &&
			r.NewLine == want.NewLine
	default:
		return r.Kind == want.Kind && r.NewLine == want.NewLine
	}
}
