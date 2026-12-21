package diffviewer

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/bluekeyes/go-gitdiff/gitdiff"
	"github.com/robinovitch61/viewport/viewport/item"
)

func osc(body string) string { return osc1717Prefix + body + osc1717Term }

// osc1717 structure: "<version>;<type>;<new>;<old>;<file>".
func TestParseDeltaOutput(t *testing.T) {
	out := osc1717Handshake + osc("1;f;;;a.go") + "a.go\n" +
		osc("1;h;10;;a.go") + "@@\n" +
		"\x1b[0m────\n" +
		osc("1;d;10;9;a.go") + "\x1b[31m-x" + osc("1;a;10;;a.go") + "+y\n" +
		osc("1;c;11;;dir;b.go") + " z\n" +
		osc("1;C;;;abc123") + osc("2;c;1;;a.go") + "commit"

	lines := parseDeltaOutput(out)
	if len(lines) != 6 {
		t.Fatalf("expected 6 rows, got %d", len(lines))
	}
	want := [][]oscRecord{
		{{Kind: osc1717KindFileHeader, File: "a.go"}},
		{{Kind: osc1717KindHunkHeader, NewLine: 10, File: "a.go"}},
		nil,
		{
			{Kind: osc1717KindDeleted, NewLine: 10, OldLine: 9, File: "a.go"},
			{Kind: osc1717KindAdded, NewLine: 10, File: "a.go"},
		},
		{{Kind: osc1717KindContext, NewLine: 11, File: "dir;b.go"}},
		nil, // unknown type and version
	}
	for i, l := range lines {
		if !reflect.DeepEqual(l.records, want[i]) {
			t.Errorf("row %d: expected %+v, got %+v", i, want[i], l.records)
		}
	}
	if got := lines[3].item.Content(); got != "\x1b[31m-x+y" {
		t.Errorf("expected the records stripped from the text, got %q", got)
	}
}

func TestParseRecords_UnquotesFileName(t *testing.T) {
	for raw, want := range map[string]string{
		`\303\244.txt`:   "ä.txt",
		`"\303\244.txt"`: "ä.txt",   // a rename keeps git's quotes
		`a\q.txt`:        `a\q.txt`, // not a valid escape: kept as is
	} {
		_, records := parseOSCRecords(osc("1;c;1;;"+raw) + "x")
		if len(records) != 1 || records[0].File != want {
			t.Errorf("%s: expected file %q, got %+v", raw, want, records)
		}
	}
}

func TestParseDeltaOutput_NoHandshake(t *testing.T) {
	lines := parseDeltaOutput("plain\n" + osc("1;c;1;;a.go") + " x")
	if len(lines) != 2 || lines[1].records != nil {
		t.Fatalf("expected no records without the handshake, got %+v", lines)
	}
}

func TestParseDeltaOutput_RealDelta(t *testing.T) {
	if _, err := exec.LookPath("delta"); err != nil {
		t.Skip("delta not installed")
	}
	patch := "diff --git a/a;b.go b/a;b.go\n--- a/a;b.go\n+++ b/a;b.go\n" +
		"@@ -1,2 +1,2 @@\n ctx\n-old\n+new\n"
	t.Setenv("GIT_CONFIG_PARAMETERS", "")
	cmd := exec.Command("delta", "--no-gitconfig", "--paging=never", "--side-by-side", "-w=80")
	cmd.Env = makeDeltaEnv(deltaOpts{})
	cmd.Stdin = strings.NewReader(patch)
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("delta: %v", err)
	}
	if !strings.HasPrefix(string(out), osc1717Handshake) {
		t.Skip("delta has no OSC 1717 support")
	}

	var got []oscRecord
	for _, l := range parseDeltaOutput(string(out)) {
		for _, r := range l.records {
			if r.Kind == osc1717KindContext || r.Kind == osc1717KindAdded ||
				r.Kind == osc1717KindDeleted {
				got = append(got, r)
			}
		}
	}
	want := []oscRecord{
		{Kind: osc1717KindContext, NewLine: 1, File: "a;b.go"},
		{Kind: osc1717KindContext, NewLine: 1, File: "a;b.go"},
		{Kind: osc1717KindDeleted, NewLine: 2, OldLine: 2, File: "a;b.go"},
		{Kind: osc1717KindAdded, NewLine: 2, File: "a;b.go"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("expected %+v, got %+v", want, got)
	}
}

func row(records ...oscRecord) diffLine {
	return diffLine{item: item.NewItem("x"), records: records}
}

// ctxLine is a context line n of a.go.
func ctxLine(
	n int,
) oscRecord {
	return oscRecord{Kind: osc1717KindContext, NewLine: n, File: "a.go"}
}

// hunkHeader is the header row of a hunk of a.go starting at line n.
func hunkHeader(n int) oscRecord {
	return oscRecord{Kind: osc1717KindHunkHeader, NewLine: n, File: "a.go"}
}

// unifiedAndSbs returns lines 1 to 20 of a.go in unified, and side by side with a
// decoration row before every line.
func unifiedAndSbs() (unified, sbs []diffLine) {
	for n := 1; n <= 20; n++ {
		unified = append(unified, row(ctxLine(n)))
		sbs = append(sbs, row(), row(ctxLine(n), ctxLine(n)))
	}
	return unified, sbs
}

// showing returns a model of the given height that shows lines as a.go in unified.
func showing(t *testing.T, height int, lines []diffLine) Model {
	t.Helper()
	m := newTestModel(t)
	m.SetSize(80, height)
	m.file = &cachedNode{path: "a.go", files: []*gitdiff.File{{}}, diff: lines}
	m.cache[cacheKey("a.go", false)] = m.file
	m.setLines(lines)
	return m
}

// rendered delivers the pending side-by-side render of a.go.
func rendered(m Model, lines []diffLine) Model {
	m, _ = m.Update(diffContentMsg{cacheKey: cacheKey("a.go", true), node: m.file, lines: lines})
	return m
}

func TestFindRecord(t *testing.T) {
	a := func(n int) oscRecord { return oscRecord{Kind: osc1717KindAdded, NewLine: n, File: "a.go"} }
	d := func(n, o int) oscRecord {
		return oscRecord{Kind: osc1717KindDeleted, NewLine: n, OldLine: o, File: "a.go"}
	}
	// Side-by-side: a modification is one row with d and a.
	lines := []diffLine{
		row(oscRecord{Kind: osc1717KindFileHeader, File: "a.go"}),
		row(oscRecord{Kind: osc1717KindHunkHeader, NewLine: 1, File: "a.go"}),
		row(ctxLine(1), ctxLine(1)),
		row(d(2, 2), a(2)),
		row(a(3)),
		row(),
		row(ctxLine(4), ctxLine(4)),
	}
	tests := []struct {
		name string
		want oscRecord
		row  int
	}{
		{"deleted by old line", d(99, 2), 3},
		{"deleted, other old line", d(2, 99), -1},
		{"added on the right of a row", a(2), 3},
		{"added", a(3), 4},
		{"hunk", oscRecord{Kind: osc1717KindHunkHeader, NewLine: 1, File: "a.go"}, 1},
		{"file", oscRecord{Kind: osc1717KindFileHeader, File: "a.go"}, 0},
		{"past the end", ctxLine(9), -1},
		{"other file", oscRecord{Kind: osc1717KindContext, NewLine: 1, File: "b.go"}, -1},
	}
	for _, tt := range tests {
		if got := findOSCRecord(lines, tt.want); got != tt.row {
			t.Errorf("%s: expected row %d, got %d", tt.name, tt.row, got)
		}
	}
}

func TestSetSideBySide_KeepsPosition(t *testing.T) {
	unified, sbs := unifiedAndSbs()
	unified = slices.Insert(unified, 7, row(ctxLine(7))) // line 7 wraps in unified only
	m := showing(t, 4, unified)
	m.cache[cacheKey("a.go", true)] = &cachedNode{path: "a.go", files: m.file.files, diff: sbs}
	m.ScrollDown(7) // line 7's wrapped row at the top

	m.SetSideBySide(true)
	if got := m.fvp.GetItemMetrics().FirstVisibleItemIdx; got != 13 {
		t.Fatalf("expected row 13 (line 7) at the top, got %d", got)
	}
}

func TestSetSideBySide_KeepsRecordlessTopRow(t *testing.T) {
	unified, _ := unifiedAndSbs()
	lines := append([]diffLine{row(), row()}, unified...) // a two-row preamble
	m := showing(t, 4, lines)
	// A new file renders the same in both modes, so `s` re-shows the same lines.
	m.file.files[0].IsNew = true
	m.ScrollDown(1) // the preamble's second row at the top

	m.SetSideBySide(true)
	if got := m.fvp.GetItemMetrics().FirstVisibleItemIdx; got != 1 {
		t.Fatalf("expected row 1 to stay at the top, got %d", got)
	}
}

func TestSetSideBySide_UserMoveDuringRender(t *testing.T) {
	unified, sbs := unifiedAndSbs()
	for _, key := range []string{"g", "G", "j"} {
		m := showing(t, 6, unified)
		m.ScrollDown(10)

		m.SetSideBySide(true) // renders async: the anchor is pending
		m, _ = m.Update(tea.KeyPressMsg{Code: rune(key[0]), Text: key})
		m = rendered(m, sbs)
		metrics := m.fvp.GetItemMetrics()
		got, _ := firstOSCRecord(sbs, metrics.FirstVisibleItemIdx)
		switch {
		case key == "g" && metrics.FirstVisibleItemIdx != 0:
			t.Errorf("g: expected the top, got row %d", metrics.FirstVisibleItemIdx)
		case key == "G" && metrics.LastVisibleItemIdx != len(sbs)-1:
			t.Errorf("G: expected the bottom, got row %d", metrics.LastVisibleItemIdx)
		case key == "j" && got != ctxLine(12):
			t.Errorf("j: expected line 12 at the top, got line %d", got.NewLine)
		}
	}
}

func TestSetSideBySide_WheelAtTheBottomKeepsG(t *testing.T) {
	unified, sbs := unifiedAndSbs()
	m := showing(t, 4, unified)
	m.ScrollDown(5)

	m.SetSideBySide(true) // renders async: the anchor is pending
	m, _ = m.Update(tea.KeyPressMsg{Code: 'G', Text: "G"})
	m.ScrollDown(3) // already at the bottom: doesn't move
	m = rendered(m, sbs)
	if got := m.fvp.GetItemMetrics().LastVisibleItemIdx; got != len(sbs)-1 {
		t.Fatalf("expected the bottom, got last row %d", got)
	}
}

func TestSetSideBySide_WheelDuringRender(t *testing.T) {
	unified, sbs := unifiedAndSbs()
	m := showing(t, 6, unified)
	m.ScrollDown(5)

	m.SetSideBySide(true) // renders async: the anchor is pending
	m.ScrollDown(3)       // the wheel moves the old render
	m = rendered(m, sbs)

	if got, _ := firstOSCRecord(
		sbs,
		m.fvp.GetItemMetrics().FirstVisibleItemIdx,
	); got != ctxLine(
		9,
	) {
		t.Fatalf("expected line 9 at the top, got line %d", got.NewLine)
	}
}

func TestSwitchToUncachedNode_HasNoRecord(t *testing.T) {
	a := []diffLine{row(oscRecord{Kind: osc1717KindContext, NewLine: 40, File: "a.go"})}
	b := &gitdiff.File{OldName: "b.go", NewName: "b.go"}
	switches := map[string]func(Model) Model{
		"file": func(m Model) Model { m, _ = m.SetFilePatch(b); return m },
		"dir":  func(m Model) Model { m, _ = m.SetDirPatch("pkg", []*gitdiff.File{b}); return m },
	}
	for name, switchTo := range switches {
		m := newTestModel(t)
		m.SetSize(80, 6)
		m.setLines(a)
		m = switchTo(m)
		if rec, ok := m.currentOSCRecord(); ok {
			t.Errorf("%s: expected no record before the render lands, got %+v", name, rec)
		}
	}
}

func TestSetSideBySide_EdgeKeyAtTheEdge(t *testing.T) {
	unified, sbs := unifiedAndSbs()
	for _, key := range []string{"g", "G"} {
		m := showing(t, 4, unified)
		if key == "G" {
			m.fvp.GoToBottom()
		}

		m.SetSideBySide(true)
		m, _ = m.Update(tea.KeyPressMsg{Code: rune(key[0]), Text: key}) // already there
		m = rendered(m, sbs)
		metrics := m.fvp.GetItemMetrics()
		if key == "g" && metrics.FirstVisibleItemIdx != 0 {
			t.Errorf("g: expected the top, got row %d", metrics.FirstVisibleItemIdx)
		}
		if key == "G" && metrics.LastVisibleItemIdx != len(sbs)-1 {
			t.Errorf("G: expected the bottom, got row %d", metrics.LastVisibleItemIdx)
		}
	}
}

func TestSetSideBySide_ResizeDuringRenderKeepsAnchor(t *testing.T) {
	unified, sbs := unifiedAndSbs()
	m := showing(t, 6, unified)
	m.ScrollDown(10)

	m.SetSideBySide(true)
	m, _ = m.Update(tea.KeyPressMsg{Code: 'G', Text: "G"})
	m.SetSize(81, 6) // a resize before the render lands
	m = rendered(m, sbs)
	if got := m.fvp.GetItemMetrics().LastVisibleItemIdx; got != len(sbs)-1 {
		t.Fatalf("expected the bottom, got row %d", got)
	}
}

func TestAnchorRow(t *testing.T) {
	// A row without a record, line 1 wrapped over two rows, then line 2.
	lines := []diffLine{row(), row(ctxLine(1)), row(ctxLine(1)), row(ctxLine(2))}
	tests := []struct {
		name   string
		rec    oscRecord
		offset int
		row    int
		ok     bool
	}{
		{"on the line", ctxLine(1), 0, 1, true},
		{"a row above it", ctxLine(1), -1, 0, true},
		{"above the first row", ctxLine(1), -5, 0, true},
		{"its wrapped row", ctxLine(1), 1, 2, true},
		{"not onto the next line", ctxLine(1), 5, 2, true},
		{"not past the last row", ctxLine(2), 3, 3, true},
		{"gone", ctxLine(9), 0, 0, false},
	}
	for _, tt := range tests {
		if row, ok := anchorRow(lines, tt.rec, tt.offset); row != tt.row || ok != tt.ok {
			t.Errorf("%s: expected row %d (%v), got %d (%v)", tt.name, tt.row, tt.ok, row, ok)
		}
	}
}

func TestHunkRow(t *testing.T) {
	f := func(file string) oscRecord { return oscRecord{Kind: osc1717KindFileHeader, File: file} }
	h := func(n int, file string) oscRecord {
		return oscRecord{Kind: osc1717KindHunkHeader, NewLine: n, File: file}
	}
	c := func(n int, file string) oscRecord { return oscRecord{Kind: osc1717KindContext, NewLine: n, File: file} }
	d := func(n, o int) oscRecord {
		return oscRecord{Kind: osc1717KindDeleted, NewLine: n, OldLine: o, File: "c.go"}
	}
	lines := []diffLine{
		row(f("a.go")), row(f("a.go")), row(),
		row(h(1, "a.go")), row(h(1, "a.go")), row(h(1, "a.go")), // 3: overline, header, underline
		row(c(1, "a.go")), row(),
		row(h(27, "a.go")), row(h(27, "a.go")), row(h(27, "a.go")), // 8
		row(c(27, "a.go"), c(27, "a.go")), row(),
		row(f("b.go")), row(f("b.go")),
		row(h(1, "b.go")), // 15: same line as a.go's first hunk, another file
		row(c(1, "b.go")), row(c(2, "b.go")), row(),
		row(c(9, "b.go")), // 19: no header (delta skips some), a jump in line numbers
		row(f("c.go")),
		row(c(5, "c.go")), // 21: no header, a new file
		row(d(6, 10)),
		row(d(7, 12)),                        // 23: -U0, no header: old line 11 is skipped
		row(c(7, "c.go")), row(c(7, "c.go")), // a wrapped line, counted once
		row(d(8, 15)), // 26: old line 14 is skipped
		row(d(8, 16)),
		row(h(40, "c.go")), row(c(40, "c.go")), row(h(40, "c.go")), // 28, 30: c.go twice
		row(c(40, "c.go")),
	}
	tests := []struct {
		name           string
		row, dir, want int
	}{
		{"first from the file header", 0, 1, 3},
		{"next from a header's decoration row", 4, 1, 8},
		{"next into another file", 9, 1, 15},
		{"next without a header", 15, 1, 19},
		{"next in a new file without a header", 19, 1, 21},
		{"next at a one-line gap in old lines", 21, 1, 23},
		{"next after a wrapped line", 23, 1, 26},
		{"next at the same header after a hunk body", 28, 1, 30},
		{"none after the last", 30, 1, -1},
		{"prev without a header", 21, -1, 19},
		{"prev from a hunk body goes to its header", 11, -1, 8},
		{"prev from a header", 8, -1, 3},
		{"none before the first", 3, -1, -1},
	}
	for _, tt := range tests {
		if got := hunkRow(lines, tt.row, tt.dir); got != tt.want {
			t.Errorf("%s: expected row %d, got %d", tt.name, tt.want, got)
		}
	}
	if got := hunkRow([]diffLine{row(), row(), row()}, 0, 1); got != -1 {
		t.Errorf("without records: expected -1, got %d", got)
	}
}

// TestHunkStarts_RealDelta finds every hunk of real delta output, also with its h records
// removed, as delta 0.20.x prints no header for some hunks.
func TestHunkStarts_RealDelta(t *testing.T) {
	if _, err := exec.LookPath("delta"); err != nil {
		t.Skip("delta not installed")
	}
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	var old, changed []string
	for n := 1; n <= 40; n++ {
		old = append(old, fmt.Sprintf("line %d", n))
		switch n {
		case 10, 11, 13, 30: // deleted: 10-11 and 13 are separate hunks with -U0
		case 5, 35:
			changed = append(changed, fmt.Sprintf("line %d changed", n))
		case 20:
			changed = append(changed, "line 20", "added a", "added b")
		case 25: // wraps in side-by-side at 80 columns
			changed = append(changed, "line 25 "+strings.Repeat("long ", 20))
		default:
			changed = append(changed, fmt.Sprintf("line %d", n))
		}
	}
	dir := t.TempDir()
	for name, lines := range map[string][]string{"a.txt": old, "b.txt": changed} {
		data := []byte(strings.Join(lines, "\n") + "\n")
		if err := os.WriteFile(filepath.Join(dir, name), data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("GIT_CONFIG_PARAMETERS", "")

	withoutH := func(lines []diffLine) []diffLine {
		for i, l := range lines {
			lines[i].records = slices.DeleteFunc(l.records, func(r oscRecord) bool {
				return r.Kind == osc1717KindHunkHeader
			})
		}
		return lines
	}
	for _, context := range []string{"-U0", "-U1", "-U3"} {
		cmd := exec.Command(
			"git",
			"diff",
			"--no-index",
			"--no-color",
			"--no-ext-diff",
			context,
			"a.txt",
			"b.txt",
		)
		cmd.Dir = dir
		patch, err := cmd.Output()
		if exit, ok := err.(*exec.ExitError); err != nil && (!ok || exit.ExitCode() != 1) {
			t.Fatalf("git diff: %v", err) // it exits 1 when the files differ
		}
		want := bytes.Count(patch, []byte("\n@@ "))
		if want == 0 {
			t.Fatalf("git diff %s: no hunks", context)
		}
		for _, sbs := range []bool{false, true} {
			args := []string{"--no-gitconfig", "--paging=never", "-w=80"}
			if sbs {
				args = append(args, "--side-by-side")
			}
			cmd := exec.Command("delta", args...)
			cmd.Env = makeDeltaEnv(deltaOpts{})
			cmd.Stdin = bytes.NewReader(patch)
			out, err := cmd.Output()
			if err != nil {
				t.Fatalf("delta: %v", err)
			}
			if !strings.HasPrefix(string(out), osc1717Handshake) {
				t.Skip("delta has no OSC 1717 support")
			}
			lines := parseDeltaOutput(string(out))
			if got := len(hunkStarts(lines)); got != want {
				t.Errorf("%s side-by-side=%v: expected %d hunks, got %d", context, sbs, want, got)
			}
			if got := len(hunkStarts(withoutH(lines))); got != want {
				t.Errorf("%s side-by-side=%v without h records: expected %d hunks, got %d",
					context, sbs, want, got)
			}
		}
	}
}

func TestGoToHunk(t *testing.T) {
	var lines []diffLine
	for _, start := range []int{1, 20} {
		lines = append(lines, row(hunkHeader(start)), row(hunkHeader(start)))
		for n := start; n < start+10; n++ {
			lines = append(lines, row(ctxLine(n)))
		}
	}
	m := showing(t, 4, lines)
	top := func() int { return m.fvp.GetItemMetrics().FirstVisibleItemIdx }

	m.GoToHunk(1)
	if top() != 12 {
		t.Fatalf("expected the second hunk at the top, got row %d", top())
	}
	m.GoToHunk(1)
	if top() != 12 {
		t.Fatalf("expected to stay at the last hunk, got row %d", top())
	}
	m.GoToHunk(-1)
	m.GoToHunk(-1)
	if top() != 0 {
		t.Fatalf("expected to stay at the first hunk, got row %d", top())
	}

	m.SetSelectionEnabled(true)
	m.GoToHunk(1)
	if got := m.fvp.GetSelectedItemIdx(); got != 12 {
		t.Fatalf("expected the second hunk selected, got row %d", got)
	}
}

func TestGoToHunk_IgnoredWhileFiltering(t *testing.T) {
	lines := []diffLine{row(), row(hunkHeader(1)), row(hunkHeader(1))}
	m := showing(t, 8, lines)
	m.SetSelectionEnabled(true)
	m.fvp.SetMatchingItemsOnly(true)
	m.GoToHunk(1)
	if got := m.fvp.GetSelectedItemIdx(); got != 0 {
		t.Fatalf("expected no jump while showing matching lines only, got row %d", got)
	}
}

func TestGoToHunk_NearTheEnd(t *testing.T) {
	var lines []diffLine
	for _, hunk := range [][2]int{{1, 3}, {10, 3}, {20, 1}, {30, 1}, {40, 1}} {
		lines = append(lines, row(hunkHeader(hunk[0])))
		for n := hunk[0]; n < hunk[0]+hunk[1]; n++ {
			lines = append(lines, row(ctxLine(n)))
		}
	}
	m := showing(t, 8, lines) // 6 rows of 14: the top can't go below row 8
	top := func() int { return m.fvp.GetItemMetrics().FirstVisibleItemIdx }

	for range 4 {
		m.GoToHunk(1) // rows 4, 8, then 10 and 12, which stay at row 8
	}
	m.GoToHunk(-1)
	m.GoToHunk(-1)
	if top() != 8 {
		t.Fatalf("expected [ twice from the last hunk to show row 8, got row %d", top())
	}
	m.GoToHunk(-1)
	if top() != 4 {
		t.Fatalf("expected [ to reach the second hunk (row 4), got row %d", top())
	}

	m.GoToHunk(1)
	m.GoToHunk(1) // row 10, which stays at row 8
	m.SetSelectionEnabled(true)
	m.GoToHunk(-1)
	if m.fvp.GetSelectedItemIdx() != 4 {
		t.Fatalf("expected [ from the selected row 8 to select row 4, got row %d",
			m.fvp.GetSelectedItemIdx())
	}
}

func TestGoToHunk_DuringRender(t *testing.T) {
	var unified, sbs []diffLine
	for _, start := range []int{1, 20} {
		unified = append(unified, row(hunkHeader(start)))
		sbs = append(
			sbs,
			row(hunkHeader(start)),
			row(hunkHeader(start)),
			row(hunkHeader(start)),
		) // a boxed header
		for n := start; n < start+10; n++ {
			unified = append(unified, row(ctxLine(n)))
			// A decoration row before every line.
			sbs = append(sbs, row(), row(ctxLine(n), ctxLine(n)))
		}
	}
	m := showing(t, 4, unified)

	m.SetSideBySide(true) // renders async: the anchor is pending
	m.GoToHunk(1)
	m = rendered(m, sbs)
	if got := m.fvp.GetItemMetrics().FirstVisibleItemIdx; got != 23 {
		t.Fatalf("expected the second hunk's header (row 23) at the top, got row %d", got)
	}
}
