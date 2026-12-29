package logview

import (
	"fmt"
	"strings"

	"github.com/atotto/clipboard"
	"github.com/charmbracelet/bubbles/textinput"
	"github.com/charmbracelet/bubbles/viewport"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/altinukshini/gha-tui/internal/ui"
)

// pendingKind describes a content update deferred while visual mode is active.
type pendingKind int

const (
	pendingNone pendingKind = iota
	pendingSetContent
	pendingUpdateContent
)

type Model struct {
	viewport viewport.Model
	content  string
	jobName  string
	width    int
	height   int
	ready    bool
	loading  bool

	// Word wrap
	wrap            bool
	sourceToWrapped []int // maps source line index → first wrapped line index

	// In-log search
	searchInput textinput.Model
	searching   bool
	searchQuery string
	matchLines  []int // 0-based line indices of matches (in source lines)
	matchIndex  int   // current match position
	matchTotal  int

	// Jump highlight (from cross-log search result)
	jumpLine int // 0-based source line to highlight, -1 = none

	// Live tailing for in-progress jobs
	tailing bool

	// Persistent cursor (0-based source line index), shown in normal mode too
	cursor int

	// Linewise visual selection (anchored at cursor)
	visual       bool
	visualAnchor int

	// Content updates deferred while visual selection is active (frozen view)
	pendingKind    pendingKind
	pendingJobName string
	pendingContent string
}

func New() Model {
	ti := textinput.New()
	ti.Placeholder = "Search in log..."
	ti.CharLimit = 256
	return Model{searchInput: ti, jumpLine: -1, wrap: true}
}

func (m *Model) SetContent(jobName, content string) {
	if m.visual {
		m.pendingKind = pendingSetContent
		m.pendingJobName = jobName
		m.pendingContent = content
		return
	}
	m.jobName = jobName
	m.content = content
	m.cursor = firstContentLine(strings.Split(content, "\n"))
	m.loading = false
	m.searchQuery = ""
	m.matchLines = nil
	m.matchIndex = 0
	m.matchTotal = 0
	m.jumpLine = -1
	if m.ready {
		m.refreshViewport()
		m.viewport.GotoTop()
	}
}

func (m *Model) SetLoading() {
	if m.visual {
		// Keep the frozen log visible while selecting.
		return
	}
	m.loading = true
}

func (m *Model) GotoLine(line int) {
	if m.visual {
		return
	}
	if line > 0 {
		target := line - 1 // convert 1-based to 0-based
		if n := m.lineCount(); n > 0 && target >= n {
			target = n - 1
		}
		m.cursor = target
		m.jumpLine = target
		m.refreshViewport()
		m.viewport.SetYOffset(m.wrappedLineFor(target))
	}
}

// UpdateContent replaces the log content while preserving scroll position and
// the cursor's source line. If the viewport was at the bottom (following), it
// auto-scrolls to bottom; otherwise it restores the previous YOffset.
func (m *Model) UpdateContent(content string) {
	if m.visual {
		if m.pendingKind == pendingSetContent {
			m.pendingContent = content
		} else {
			m.pendingKind = pendingUpdateContent
			m.pendingContent = content
		}
		return
	}
	m.content = content
	if !m.ready {
		return
	}

	wasAtBottom := m.viewport.AtBottom()
	prevOffset := m.viewport.YOffset

	// Keep the cursor on the same source line while content updates (e.g.
	// live step progress); clamp it if the content shrank.
	n := m.lineCount()
	if m.cursor >= n {
		m.cursor = n - 1
	}
	if m.cursor < 0 {
		m.cursor = 0
	}

	m.refreshViewport()

	if wasAtBottom {
		m.viewport.GotoBottom()
	} else {
		maxOffset := m.viewport.TotalLineCount() - m.viewport.VisibleLineCount()
		if maxOffset < 0 {
			maxOffset = 0
		}
		if prevOffset > maxOffset {
			m.viewport.GotoBottom()
		} else {
			m.viewport.SetYOffset(prevOffset)
		}
	}
}

func (m *Model) SetTailing(tailing bool) {
	if m.tailing == tailing {
		return
	}
	m.tailing = tailing
	// Re-render so the cursor highlight is hidden/shown immediately.
	if m.ready && m.content != "" {
		m.refreshViewport()
	}
}

// cursorLine returns the source line that should be rendered as the cursor,
// or -1 when no cursor is shown (i.e. the live step-progress view).
func (m Model) cursorLine() int {
	if m.tailing {
		return -1
	}
	return m.cursor
}

// handleMovement applies cursor movement keys. It returns true when the key
// was handled. Shared by normal and visual mode; in visual mode movement also
// extends the selection because the selection is anchored at the cursor.
func (m *Model) handleMovement(key string) bool {
	switch key {
	case "j", "down":
		m.moveCursor(1)
	case "k", "up":
		m.moveCursor(-1)
	case "pgdown", "ctrl+d", "ctrl+f", " ", "f":
		m.moveCursor(m.pageSize())
	case "pgup", "ctrl+u", "ctrl+b", "b":
		m.moveCursor(-m.pageSize())
	case "u":
		half := m.pageSize() / 2
		if half < 1 {
			half = 1
		}
		m.moveCursor(-half)
	case "g":
		m.moveCursor(-m.lineCount())
	case "G":
		m.moveCursor(m.lineCount())
	default:
		return false
	}
	return true
}

// scrollStepView handles pager-style scrolling for the live step-progress view,
// where there is no visible cursor and visual selection is unavailable.
// Returns true if the key was handled.
func (m *Model) scrollStepView(key string) bool {
	switch key {
	case "j", "down":
		m.viewport.ScrollDown(1)
	case "k", "up":
		m.viewport.ScrollUp(1)
	case "pgdown", "ctrl+d", "ctrl+f", " ", "f":
		m.viewport.PageDown()
	case "pgup", "ctrl+u", "ctrl+b", "b":
		m.viewport.PageUp()
	case "u":
		m.viewport.HalfPageUp()
	case "g":
		m.viewport.GotoTop()
	case "G":
		m.viewport.GotoBottom()
	default:
		return false
	}
	return true
}

func (m Model) IsSearching() bool {
	return m.searching
}

// IsVisual reports whether linewise visual selection mode is active.
func (m Model) IsVisual() bool {
	return m.visual
}

// selectionRange returns the ordered (start, end) source line indices of the
// current selection, with start <= end.
func (m Model) selectionRange() (int, int) {
	a, c := m.visualAnchor, m.cursor
	if a > c {
		a, c = c, a
	}
	return a, c
}

func (m Model) lineCount() int {
	if m.content == "" {
		return 0
	}
	return strings.Count(m.content, "\n") + 1
}

// firstContentLine returns the index of the first non-blank line, so the
// cursor starts on readable content (step progress views begin with a blank
// line). Falls back to 0 for empty or all-blank content.
func firstContentLine(lines []string) int {
	for i, line := range lines {
		if strings.TrimSpace(line) != "" {
			return i
		}
	}
	return 0
}

// selectedLines returns the raw source lines covered by the current selection
// (or nil when not in visual mode).
func (m Model) selectedLines() []string {
	if !m.visual || m.content == "" {
		return nil
	}
	lines := strings.Split(m.content, "\n")
	start, end := m.selectionRange()
	if start < 0 {
		start = 0
	}
	if end >= len(lines) {
		end = len(lines) - 1
	}
	if start > end || start >= len(lines) {
		return nil
	}
	out := make([]string, end-start+1)
	copy(out, lines[start:end+1])
	return out
}

func (m *Model) enterVisual() {
	if m.tailing {
		return
	}
	n := m.lineCount()
	if n == 0 {
		return
	}
	cur := m.cursor
	if cur < 0 {
		cur = 0
	}
	if cur >= n {
		cur = n - 1
	}
	m.cursor = cur
	m.visual = true
	m.visualAnchor = cur
	m.refreshViewport()
	m.ensureCursorVisible()
}

func (m *Model) exitVisual() {
	m.visual = false
	// Apply any content updates deferred while the selection was active.
	switch m.pendingKind {
	case pendingSetContent:
		job, content := m.pendingJobName, m.pendingContent
		m.pendingKind = pendingNone
		m.pendingJobName = ""
		m.pendingContent = ""
		m.SetContent(job, content)
	case pendingUpdateContent:
		content := m.pendingContent
		m.pendingKind = pendingNone
		m.pendingContent = ""
		m.UpdateContent(content)
	default:
		if m.ready {
			m.refreshViewport()
		}
	}
}

func (m *Model) pageSize() int {
	h := m.viewport.Height
	if h < 1 {
		h = 1
	}
	return h
}

// moveCursor moves the persistent cursor by delta source lines, clamps it to
// the log bounds, refreshes the viewport, and scrolls to keep it visible.
func (m *Model) moveCursor(delta int) {
	n := m.lineCount()
	if n == 0 {
		return
	}
	c := m.cursor + delta
	if c < 0 {
		c = 0
	}
	if c >= n {
		c = n - 1
	}
	m.cursor = c
	m.refreshViewport()
	m.ensureCursorVisible()
}

func (m *Model) ensureCursorVisible() {
	if m.sourceToWrapped == nil || m.cursor >= len(m.sourceToWrapped) {
		return
	}
	line := m.sourceToWrapped[m.cursor]
	h := m.viewport.Height
	if h <= 0 {
		h = 1
	}
	top := m.viewport.YOffset
	if line < top {
		m.viewport.SetYOffset(line)
	} else if line >= top+h {
		m.viewport.SetYOffset(line - h + 1)
	}
}

func copyToClipboardCmd(text string, lineCount int) tea.Cmd {
	return func() tea.Msg {
		if err := clipboard.WriteAll(text); err != nil {
			return ui.StatusMsg{Text: fmt.Sprintf("Copy failed: %v", err)}
		}
		word := "lines"
		if lineCount == 1 {
			word = "line"
		}
		return ui.StatusMsg{Text: fmt.Sprintf("Copied %d %s", lineCount, word)}
	}
}

func (m Model) Init() tea.Cmd {
	return nil
}

func (m Model) Update(msg tea.Msg) (Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.KeyMsg:
		if m.searching {
			switch msg.String() {
			case "enter":
				query := m.searchInput.Value()
				if query != "" {
					m.searchQuery = query
					m.findMatches()
					if len(m.matchLines) > 0 {
						m.matchIndex = 0
						m.cursor = m.matchLines[0]
					}
					m.refreshViewport()
					if len(m.matchLines) > 0 {
						m.viewport.SetYOffset(m.wrappedLineFor(m.matchLines[0]))
					}
				}
				m.searching = false
				m.searchInput.Blur()
				return m, nil
			case "esc":
				m.searching = false
				m.searchInput.Blur()
				return m, nil
			}
			var cmd tea.Cmd
			m.searchInput, cmd = m.searchInput.Update(msg)
			return m, cmd
		}

		if m.visual {
			return m.updateVisual(msg)
		}

		// While showing live step progress, there is no cursor: scroll the
		// viewport directly like before.
		if m.tailing {
			if m.scrollStepView(msg.String()) {
				return m, nil
			}
		} else if m.handleMovement(msg.String()) {
			return m, nil
		}

		switch msg.String() {
		case "/":
			m.searching = true
			m.jumpLine = -1
			m.searchInput.SetValue("")
			m.searchInput.Focus()
			return m, textinput.Blink
		case "n":
			if len(m.matchLines) > 0 {
				m.matchIndex = (m.matchIndex + 1) % len(m.matchLines)
				m.cursor = m.matchLines[m.matchIndex]
				m.refreshViewport()
				m.viewport.SetYOffset(m.wrappedLineFor(m.matchLines[m.matchIndex]))
			}
			return m, nil
		case "N":
			if len(m.matchLines) > 0 {
				m.matchIndex = (m.matchIndex - 1 + len(m.matchLines)) % len(m.matchLines)
				m.cursor = m.matchLines[m.matchIndex]
				m.refreshViewport()
				m.viewport.SetYOffset(m.wrappedLineFor(m.matchLines[m.matchIndex]))
			}
			return m, nil
		case "v":
			if m.tailing {
				// Visual selection only applies to real log content, not the
				// live step-progress view shown while a job is still running.
				return m, func() tea.Msg {
					return ui.StatusMsg{Text: "Log not available yet — job still running"}
				}
			}
			m.enterVisual()
			return m, nil
		case "Y":
			// Normal mode: copy the whole raw log.
			if m.content == "" {
				return m, nil
			}
			count := strings.Count(m.content, "\n")
			if !strings.HasSuffix(m.content, "\n") {
				count++
			}
			if count < 1 {
				count = 1
			}
			return m, copyToClipboardCmd(m.content, count)
		case "w":
			m.wrap = !m.wrap
			if m.content != "" {
				m.refreshViewport()
				if !m.tailing {
					m.ensureCursorVisible()
				}
			}
			return m, nil
		}

	case tea.WindowSizeMsg:
		m.width = msg.Width
		m.height = msg.Height
		headerH := 1
		if m.searching {
			headerH = 2
		}
		if !m.ready {
			m.viewport = viewport.New(msg.Width, msg.Height-headerH)
			m.ready = true
			if m.content != "" {
				m.refreshViewport()
				m.ensureCursorVisible()
			}
		} else {
			m.viewport.Width = msg.Width
			m.viewport.Height = msg.Height - headerH
			if m.content != "" {
				m.refreshViewport()
				m.ensureCursorVisible()
			}
		}
	}

	var cmd tea.Cmd
	if _, isKey := msg.(tea.KeyMsg); !isKey {
		m.viewport, cmd = m.viewport.Update(msg)
	}
	return m, cmd
}

// updateVisual handles keys while linewise visual selection mode is active.
func (m Model) updateVisual(msg tea.KeyMsg) (Model, tea.Cmd) {
	switch msg.String() {
	case "esc", "v":
		m.exitVisual()
		return m, nil
	case "y":
		lines := m.selectedLines()
		m.exitVisual()
		if len(lines) == 0 {
			return m, nil
		}
		return m, copyToClipboardCmd(strings.Join(lines, "\n"), len(lines))
	default:
		m.handleMovement(msg.String())
	}
	return m, nil
}

func (m *Model) findMatches() {
	m.matchLines = nil
	if m.searchQuery == "" || m.content == "" {
		m.matchTotal = 0
		return
	}
	query := strings.ToLower(m.searchQuery)
	lines := strings.Split(m.content, "\n")
	for i, line := range lines {
		if strings.Contains(strings.ToLower(line), query) {
			m.matchLines = append(m.matchLines, i)
		}
	}
	m.matchTotal = len(m.matchLines)
}

// refreshViewport wraps content (if enabled), applies search/jump highlights,
// and sets the result into the viewport. It also builds the source-to-wrapped
// line mapping used for search navigation.
func (m *Model) refreshViewport() {
	if !m.ready || m.content == "" {
		if m.ready {
			m.viewport.SetContent("")
		}
		m.sourceToWrapped = nil
		return
	}

	sourceLines := strings.Split(m.content, "\n")

	// Build highlight lookup
	matchSet := make(map[int]bool)
	for _, idx := range m.matchLines {
		matchSet[idx] = true
	}
	currentMatchLine := -1
	if m.matchIndex >= 0 && m.matchIndex < len(m.matchLines) {
		currentMatchLine = m.matchLines[m.matchIndex]
	}

	highlightStyle := lipgloss.NewStyle().Background(lipgloss.Color("#374151"))
	currentStyle := lipgloss.NewStyle().Background(lipgloss.Color("#92400E")).Bold(true)
	selectStyle := lipgloss.NewStyle().Background(lipgloss.Color("#1E3A8A")).Foreground(lipgloss.Color("#F9FAFB"))
	selectCursorStyle := lipgloss.NewStyle().Background(lipgloss.Color("#2563EB")).Foreground(lipgloss.Color("#F9FAFB")).Bold(true)
	cursorStyle := lipgloss.NewStyle().Background(lipgloss.Color("#312E81")).Foreground(lipgloss.Color("#F9FAFB"))

	hasSel := m.visual
	selStart, selEnd := -1, -1
	if hasSel {
		selStart, selEnd = m.selectionRange()
	}
	cursorLine := m.cursorLine()

	wrapWidth := m.width
	doWrap := m.wrap && wrapWidth > 0

	m.sourceToWrapped = make([]int, len(sourceLines))
	var wrappedLines []string

	for i, line := range sourceLines {
		m.sourceToWrapped[i] = len(wrappedLines)

		// Wrap the raw line first (before adding ANSI codes)
		var segments []string
		if doWrap {
			segments = wrapLine(line, wrapWidth)
		} else {
			segments = []string{line}
		}

		// Apply highlight to all segments of this source line.
		// Precedence: visual selection > cursor > search/jump highlights.
		isCursor := i == cursorLine
		switch {
		case hasSel && i >= selStart && i <= selEnd:
			style := selectStyle
			if isCursor {
				style = selectCursorStyle
			}
			renderSegmentSpan(segments, style)
		case isCursor:
			renderSegmentSpan(segments, cursorStyle)
		case i == currentMatchLine || i == m.jumpLine:
			renderSegmentSpan(segments, currentStyle)
		case matchSet[i]:
			renderSegmentSpan(segments, highlightStyle)
		}

		wrappedLines = append(wrappedLines, segments...)
	}

	m.viewport.SetContent(strings.Join(wrappedLines, "\n"))
}

// renderSegmentSpan applies style to every wrapped segment of a source line.
// Empty segments get a highlighted space so blank lines remain visible.
func renderSegmentSpan(segments []string, style lipgloss.Style) {
	for j := range segments {
		if segments[j] == "" {
			segments[j] = style.Render(" ")
		} else {
			segments[j] = style.Render(segments[j])
		}
	}
}

// wrappedLineFor translates a source line index to a viewport line index.
func (m Model) wrappedLineFor(sourceLine int) int {
	if m.sourceToWrapped == nil || sourceLine >= len(m.sourceToWrapped) {
		return sourceLine
	}
	return m.sourceToWrapped[sourceLine]
}

// wrapLine hard-wraps a single line into segments of at most width runes.
func wrapLine(line string, width int) []string {
	runes := []rune(line)
	if len(runes) <= width {
		return []string{line}
	}
	var segments []string
	for len(runes) > width {
		segments = append(segments, string(runes[:width]))
		runes = runes[width:]
	}
	if len(runes) > 0 {
		segments = append(segments, string(runes))
	}
	return segments
}

func (m Model) View() string {
	if m.loading {
		return "\n  Loading logs..."
	}
	if m.content == "" {
		return "\n  Select a job to view logs"
	}

	// Header line
	liveTag := ""
	if m.tailing {
		liveTag = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("#10B981")).Render(" [LIVE]")
	}
	wrapTag := ""
	if m.wrap {
		wrapTag = lipgloss.NewStyle().Foreground(lipgloss.Color("#6B7280")).Render(" [wrap]")
	}
	headerParts := fmt.Sprintf(" %s%s%s  %3.f%%", m.jobName, liveTag, wrapTag, m.viewport.ScrollPercent()*100)
	if m.searchQuery != "" && m.matchTotal > 0 {
		headerParts += fmt.Sprintf("  [%d/%d matches]", m.matchIndex+1, m.matchTotal)
	} else if m.searchQuery != "" {
		headerParts += "  [no matches]"
	}
	hintsText := "  /:search  n/N:match  w:wrap  g/G:top/bot  v:visual  Y:copy  esc:back"
	if m.tailing {
		hintsText = "  /:search  n/N:match  w:wrap  g/G:top/bot  Y:copy  esc:back"
	}
	if m.visual {
		start, end := m.selectionRange()
		selCount := end - start + 1
		visualTag := lipgloss.NewStyle().Bold(true).
			Foreground(lipgloss.Color("#F9FAFB")).
			Background(lipgloss.Color("#1E3A8A")).
			Render(fmt.Sprintf(" [VISUAL %d-%d: %d lines]", start+1, end+1, selCount))
		headerParts += visualTag
		hintsText = "  j/k:extend  PgUp/PgDn:page  g/G:top/bot  y:copy  esc:cancel"
	}
	hints := lipgloss.NewStyle().Foreground(lipgloss.Color("#6B7280")).Render(hintsText)
	header := lipgloss.NewStyle().Bold(true).
		Foreground(lipgloss.Color("#F9FAFB")).
		Render(headerParts) + hints

	if m.searching {
		searchLine := "  /" + m.searchInput.View()
		return header + "\n" + searchLine + "\n" + m.viewport.View()
	}

	return header + "\n" + m.viewport.View()
}
