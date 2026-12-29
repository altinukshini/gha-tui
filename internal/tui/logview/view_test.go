package logview

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/altinukshini/gha-tui/internal/ui"
)

func newTestModel(content string) Model {
	m := New()
	m, _ = m.Update(tea.WindowSizeMsg{Width: 40, Height: 10})
	m.SetContent("test-job", content)
	return m
}

func pressKey(m Model, msg tea.KeyMsg) (Model, tea.Cmd) {
	m, cmd := m.Update(msg)
	return m, cmd
}

func runeKey(s string) tea.KeyMsg {
	return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(s)}
}

func TestVisualSelectionRangeAndLines(t *testing.T) {
	m := newTestModel("l0\nl1\nl2\nl3\nl4")

	m, _ = pressKey(m, runeKey("v"))
	if !m.IsVisual() {
		t.Fatal("expected visual mode to be active")
	}

	// Extend down twice: lines 1-3 (1-based)
	m, _ = pressKey(m, runeKey("j"))
	m, _ = pressKey(m, runeKey("j"))
	got := strings.Join(m.selectedLines(), "|")
	if got != "l0|l1|l2" {
		t.Fatalf("expected l0|l1|l2, got %q", got)
	}
	start, end := m.selectionRange()
	if start != 0 || end != 2 {
		t.Fatalf("expected range 0-2, got %d-%d", start, end)
	}

	// Move back up past the anchor: direction reverses range correctly.
	m, _ = pressKey(m, runeKey("k"))
	m, _ = pressKey(m, runeKey("k"))
	m, _ = pressKey(m, runeKey("k"))
	m, _ = pressKey(m, runeKey("k"))
	got = strings.Join(m.selectedLines(), "|")
	if got != "l0" {
		t.Fatalf("expected l0, got %q", got)
	}
}

func makeLines(n int) []string {
	lines := make([]string, n)
	for i := range lines {
		lines[i] = "l" + string(rune('a'+i%26)) + string(rune('0'+i/26))
	}
	return lines
}

func TestCursorNavigationAndVisualAnchor(t *testing.T) {
	lines := makeLines(30)
	m := newTestModel(strings.Join(lines, "\n"))

	// Move the cursor down 5 lines, then anchor visual at the cursor.
	for i := 0; i < 5; i++ {
		m, _ = pressKey(m, runeKey("j"))
	}
	if m.cursor != 5 {
		t.Fatalf("expected cursor 5, got %d", m.cursor)
	}

	m, _ = pressKey(m, runeKey("v"))
	m, _ = pressKey(m, runeKey("j"))
	start, end := m.selectionRange()
	if start != 5 || end != 6 {
		t.Fatalf("expected range 5-6, got %d-%d", start, end)
	}
	if got := strings.Join(m.selectedLines(), "|"); got != lines[5]+"|"+lines[6] {
		t.Fatalf("expected %q, got %q", lines[5]+"|"+lines[6], got)
	}

	// Exiting visual keeps the cursor where it was.
	m, _ = pressKey(m, tea.KeyMsg{Type: tea.KeyEsc})
	if m.IsVisual() {
		t.Fatal("expected visual mode to exit")
	}
	if m.cursor != 6 {
		t.Fatalf("expected cursor 6 after exiting visual, got %d", m.cursor)
	}
}

func TestCursorClampsAndAutoScrolls(t *testing.T) {
	lines := makeLines(30)
	m := newTestModel(strings.Join(lines, "\n"))
	// viewport height is 9 (height 10 minus header)
	for i := 0; i < 9; i++ {
		m, _ = pressKey(m, runeKey("j"))
	}
	if m.cursor != 9 {
		t.Fatalf("expected cursor 9, got %d", m.cursor)
	}
	if m.viewport.YOffset != 1 {
		t.Fatalf("expected viewport to scroll to offset 1, got %d", m.viewport.YOffset)
	}

	// Move past the top: cursor clamps at 0.
	for i := 0; i < 15; i++ {
		m, _ = pressKey(m, runeKey("k"))
	}
	if m.cursor != 0 {
		t.Fatalf("expected cursor clamped at 0, got %d", m.cursor)
	}
	if m.viewport.YOffset != 0 {
		t.Fatalf("expected viewport at offset 0, got %d", m.viewport.YOffset)
	}

	// G goes to last line, g goes back to first.
	m, _ = pressKey(m, runeKey("G"))
	if m.cursor != len(lines)-1 {
		t.Fatalf("expected cursor at last line %d, got %d", len(lines)-1, m.cursor)
	}
	m, _ = pressKey(m, runeKey("g"))
	if m.cursor != 0 {
		t.Fatalf("expected cursor 0 after g, got %d", m.cursor)
	}
}

func TestGotoLineSetsCursor(t *testing.T) {
	lines := makeLines(30)
	m := newTestModel(strings.Join(lines, "\n"))
	m.GotoLine(10)
	if m.cursor != 9 {
		t.Fatalf("expected cursor 9, got %d", m.cursor)
	}
	if m.jumpLine != 9 {
		t.Fatalf("expected jump line 9, got %d", m.jumpLine)
	}
	// Out-of-range line clamps to the last source line.
	m.GotoLine(999)
	if m.cursor != len(lines)-1 {
		t.Fatalf("expected clamped cursor %d, got %d", len(lines)-1, m.cursor)
	}
}

func TestSearchMovesCursor(t *testing.T) {
	m := newTestModel("alpha\nbeta\nalpha2\ngamma")

	m, _ = pressKey(m, runeKey("/"))
	for _, r := range "alpha" {
		m, _ = pressKey(m, runeKey(string(r)))
	}
	m, _ = pressKey(m, tea.KeyMsg{Type: tea.KeyEnter})
	if m.cursor != 0 {
		t.Fatalf("expected cursor on first match (0), got %d", m.cursor)
	}

	m, _ = pressKey(m, runeKey("n"))
	if m.cursor != 2 {
		t.Fatalf("expected cursor on second match (2), got %d", m.cursor)
	}

	m, _ = pressKey(m, runeKey("N"))
	if m.cursor != 0 {
		t.Fatalf("expected cursor back on first match (0), got %d", m.cursor)
	}
}

func TestSetContentResetsCursor(t *testing.T) {
	m := newTestModel(strings.Join(makeLines(10), "\n"))
	for i := 0; i < 4; i++ {
		m, _ = pressKey(m, runeKey("j"))
	}
	m.SetContent("other", "a\nb\nc")
	if m.cursor != 0 {
		t.Fatalf("expected cursor reset to 0, got %d", m.cursor)
	}
}

func TestSetContentStartsCursorAtFirstContentLine(t *testing.T) {
	m := newTestModel("\n  Job: x\n  Runner: y")
	if m.cursor != 1 {
		t.Fatalf("expected cursor on first non-blank line 1, got %d", m.cursor)
	}
	// All-blank content falls back to 0.
	m.SetContent("blank", "\n\n")
	if m.cursor != 0 {
		t.Fatalf("expected cursor 0 for blank content, got %d", m.cursor)
	}
}

func TestUpdateContentKeepsCursorOnStepView(t *testing.T) {
	step1 := "\n  Job: x\n  Runner: y\n  Steps:\n  * Build 5s\n  ? Test\n"
	m := newTestModel(step1)
	m.SetTailing(true)
	if m.cursor != 1 {
		t.Fatalf("expected cursor on line 1, got %d", m.cursor)
	}
	// No cursor is rendered while showing the live step view.
	if m.cursorLine() != -1 {
		t.Fatalf("expected hidden cursor line -1, got %d", m.cursorLine())
	}
	if !m.viewport.AtBottom() {
		t.Fatal("expected short step view to be at bottom")
	}

	// A live refresh (elapsed time changes) must not move the cursor or
	// re-enable the cursor highlight.
	step2 := strings.Replace(step1, "Build 5s", "Build 6s", 1)
	m.UpdateContent(step2)
	if m.cursor != 1 {
		t.Fatalf("expected cursor to stay on line 1 after refresh, got %d", m.cursor)
	}
	if m.cursorLine() != -1 {
		t.Fatalf("expected hidden cursor line after refresh, got %d", m.cursorLine())
	}
	if !strings.Contains(m.content, "Build 6s") {
		t.Fatal("expected updated content to be applied")
	}
}

func TestStepViewScrollsWithoutMovingCursor(t *testing.T) {
	m := newTestModel(strings.Join(makeLines(30), "\n"))
	m.SetTailing(true)
	if m.cursorLine() != -1 {
		t.Fatal("expected cursor hidden while tailing")
	}

	m, _ = pressKey(m, runeKey("j"))
	if m.viewport.YOffset != 1 {
		t.Fatalf("expected viewport to scroll to 1, got %d", m.viewport.YOffset)
	}
	if m.cursor != 0 {
		t.Fatalf("expected cursor to stay at 0, got %d", m.cursor)
	}

	m, _ = pressKey(m, runeKey("G"))
	if !m.viewport.AtBottom() {
		t.Fatal("expected G to scroll step view to bottom")
	}
	m, _ = pressKey(m, runeKey("g"))
	if m.viewport.YOffset != 0 {
		t.Fatalf("expected g to scroll step view to top, got %d", m.viewport.YOffset)
	}

	// Leaving tailing restores the cursor highlight at the preserved line.
	m.SetTailing(false)
	if m.cursorLine() != 0 {
		t.Fatalf("expected cursor restored to 0, got %d", m.cursorLine())
	}
}

func TestUpdateContentClampsCursorWhenContentShrinks(t *testing.T) {
	m := newTestModel(strings.Join(makeLines(10), "\n"))
	for i := 0; i < 8; i++ {
		m, _ = pressKey(m, runeKey("j"))
	}
	if m.cursor != 8 {
		t.Fatalf("expected cursor 8, got %d", m.cursor)
	}
	m.UpdateContent("a\nb\nc")
	if m.cursor != 2 {
		t.Fatalf("expected cursor clamped to 2, got %d", m.cursor)
	}
}

func TestHeaderHintsHideVisualWhileTailing(t *testing.T) {
	m := newTestModel("l0\nl1")
	if !strings.Contains(m.View(), "v:visual") {
		t.Fatal("expected v:visual hint for normal logs")
	}
	m.SetTailing(true)
	view := m.View()
	if strings.Contains(view, "v:visual") {
		t.Fatal("v:visual hint should be hidden while tailing")
	}
	if !strings.Contains(view, "Y:copy") {
		t.Fatal("expected Y:copy hint while tailing")
	}
}

func TestWrapToggleKeepsCursorVisible(t *testing.T) {
	long := strings.Repeat("y", 90)
	lines := make([]string, 20)
	for i := range lines {
		lines[i] = long + string(rune('a'+i))
	}
	m := newTestModel(strings.Join(lines, "\n"))
	m, _ = pressKey(m, runeKey("G"))
	if m.cursor != len(lines)-1 {
		t.Fatalf("expected cursor at last line, got %d", m.cursor)
	}
	m, _ = pressKey(m, runeKey("w"))
	if m.wrap {
		t.Fatal("expected wrap off")
	}
	if m.cursor != len(lines)-1 {
		t.Fatalf("expected cursor unchanged after wrap toggle, got %d", m.cursor)
	}
	wrapped := m.sourceToWrapped[m.cursor]
	top := m.viewport.YOffset
	if wrapped < top || wrapped >= top+m.viewport.Height {
		t.Fatalf("expected cursor line %d visible in [%d,%d)", wrapped, top, top+m.viewport.Height)
	}
}

func TestVisualLineSelectionUsesRawLinesWithWrap(t *testing.T) {
	long := strings.Repeat("x", 100)
	content := "first\n" + long + "\nlast"

	for _, wrap := range []bool{true, false} {
		m := newTestModel(content)
		m.wrap = wrap
		m.refreshViewport()

		m, _ = pressKey(m, runeKey("v"))
		m, _ = pressKey(m, runeKey("G")) // extend selection to the last line

		lines := m.selectedLines()
		if len(lines) != 3 {
			t.Fatalf("wrap=%v: expected 3 lines, got %d", wrap, len(lines))
		}
		if lines[1] != long {
			t.Fatalf("wrap=%v: expected full raw long line of len %d, got len %d", wrap, len(long), len(lines[1]))
		}
	}
}

func TestVisualFreezesContentUpdates(t *testing.T) {
	m := newTestModel("old-a\nold-b")

	m, _ = pressKey(m, runeKey("v"))

	// New content while visual should be deferred, not shown.
	m.SetContent("other-job", "new-a\nnew-b")
	if m.content != "old-a\nold-b" {
		t.Fatalf("content changed while visual: %q", m.content)
	}
	if m.jobName != "test-job" {
		t.Fatalf("job name changed while visual: %q", m.jobName)
	}
	m.UpdateContent("updated-a\nupdated-b")
	if m.content != "old-a\nold-b" {
		t.Fatalf("UpdateContent changed content while visual: %q", m.content)
	}
	m.SetLoading()
	if m.loading {
		t.Fatal("SetLoading should be ignored while visual")
	}

	// Leaving visual applies the latest deferred update.
	m, _ = pressKey(m, tea.KeyMsg{Type: tea.KeyEsc})
	if m.IsVisual() {
		t.Fatal("expected visual mode to exit on esc")
	}
	if m.jobName != "other-job" {
		t.Fatalf("expected deferred job name applied, got %q", m.jobName)
	}
	// UpdateContent after SetContent replaces the pending content.
	if m.content != "updated-a\nupdated-b" {
		t.Fatalf("expected deferred content applied, got %q", m.content)
	}
}

func TestVisualYCopyExitsAndAppliesPending(t *testing.T) {
	m := newTestModel("l0\nl1\nl2")

	m, _ = pressKey(m, runeKey("v"))
	m, _ = pressKey(m, runeKey("j"))
	m.SetContent("test-job", "fresh\ncontent")

	m, cmd := pressKey(m, runeKey("y"))
	if m.IsVisual() {
		t.Fatal("expected visual mode to exit after yank")
	}
	if cmd == nil {
		t.Fatal("expected a copy command after yank")
	}
	if m.content != "fresh\ncontent" {
		t.Fatalf("expected deferred content applied after yank, got %q", m.content)
	}
}

func TestVisualEscDoesNotMutateContent(t *testing.T) {
	m := newTestModel("l0\nl1\nl2")
	m.GotoLine(2)
	m, _ = pressKey(m, runeKey("v"))
	m, _ = pressKey(m, tea.KeyMsg{Type: tea.KeyEsc})
	if m.IsVisual() {
		t.Fatal("expected visual mode to exit")
	}
	if m.content != "l0\nl1\nl2" {
		t.Fatalf("content changed unexpectedly: %q", m.content)
	}
}

func TestVisualIgnoresSearchAndWrapKeys(t *testing.T) {
	m := newTestModel("l0\nl1\nl2")
	m, _ = pressKey(m, runeKey("v"))
	m, _ = pressKey(m, runeKey("/"))
	if m.IsSearching() || !m.IsVisual() {
		t.Fatal("search should not activate during visual mode")
	}
	m, _ = pressKey(m, runeKey("w"))
	if !m.wrap {
		t.Fatal("wrap should not toggle during visual mode")
	}
	if !m.IsVisual() {
		t.Fatal("visual mode should remain active")
	}
}

func TestVisualDisabledWhileTailing(t *testing.T) {
	m := newTestModel("  V Build (2m13s)\n  * Test (running)")
	m.SetTailing(true)

	m, cmd := pressKey(m, runeKey("v"))
	if m.IsVisual() {
		t.Fatal("visual mode should be disabled while tailing")
	}
	if cmd == nil {
		t.Fatal("expected a status message command")
	}
	msg, ok := cmd().(ui.StatusMsg)
	if !ok || !strings.Contains(msg.Text, "job still running") {
		t.Fatalf("unexpected status msg: %#v", cmd())
	}

	// Once the job completes (tailing off), visual mode works again.
	m.SetTailing(false)
	m, _ = pressKey(m, runeKey("v"))
	if !m.IsVisual() {
		t.Fatal("visual mode should be available once tailing is off")
	}
}

func TestWholeLogYank(t *testing.T) {
	m := newTestModel("a\nb\nc\n")
	_, cmd := pressKey(m, runeKey("Y"))
	if cmd == nil {
		t.Fatal("expected copy command for whole-log yank")
	}
}
