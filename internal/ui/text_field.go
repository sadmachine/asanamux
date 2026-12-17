package ui

import (
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

type textField struct {
	value     string
	cursor    int // byte offset
	width     int
	goal      int // preferred column plus one during vertical movement
	multiline bool
}

func (f *textField) String() string { return f.value }

func (f *textField) insert(s string) {
	f.goal = 0
	f.value = f.value[:f.cursor] + s + f.value[f.cursor:]
	f.cursor += len(s)
}

func (f *textField) paste(s string) {
	s = strings.ReplaceAll(strings.ReplaceAll(s, "\r\n", "\n"), "\r", "\n")
	if !f.multiline {
		s = strings.Join(strings.Fields(s), " ")
	}
	f.insert(s)
}

// nextCell returns the text and terminal width of one cursor step.
func nextCell(s string) (string, int) {
	if strings.HasPrefix(s, "\t") {
		return "\t", 4 // Lip Gloss default tab width
	}
	return ansi.FirstGraphemeCluster(s, ansi.GraphemeWidth)
}

func (f *textField) key(msg tea.KeyPressMsg) bool {
	switch k := msg.String(); k {
	case "left", "backspace":
		end := f.cursor
		for i := max(0, strings.LastIndexByte(f.value[:end], '\n')); i < end; {
			f.cursor = i
			g, _ := nextCell(f.value[i:end])
			i += len(g)
		}
		if k == "backspace" {
			f.value = f.value[:f.cursor] + f.value[end:]
		}
	case "right":
		g, _ := nextCell(f.value[f.cursor:])
		f.cursor += len(g)
	case "up", "down":
		if !f.multiline {
			return false
		}
		f.vertical(k == "up")
		return true
	default:
		if msg.Text == "" || strings.ContainsAny(msg.Text, "\r\n\t") {
			return false
		}
		f.insert(msg.Text)
	}
	f.goal = 0
	return true
}

// rows returns byte offsets of visual line starts. Keep whitespace in the
// buffer so a soft wrap never changes the submitted text.
func (f *textField) rows() ([]int, int) {
	starts := []int{0}
	col, word := 0, 0
	for i := 0; i < len(f.value); {
		g, w := nextCell(f.value[i:])
		if g == "\n" {
			if f.width > 0 && col == f.width {
				starts = append(starts, i)
			}
			i++
			starts = append(starts, i)
			col, word = 0, i
			continue
		}
		if f.width > 0 && col > 0 && col+w > f.width {
			if word > starts[len(starts)-1] && g != " " {
				i = word
			}
			starts = append(starts, i)
			col, word = 0, i
			continue
		}
		col += w
		i += len(g)
		if g == " " || g == "\t" {
			word = i
		}
	}
	if f.width > 0 && col >= f.width {
		starts = append(starts, len(f.value))
	}
	row := 0
	for row+1 < len(starts) && starts[row+1] <= f.cursor {
		row++
	}
	return starts, row
}

func (f *textField) vertical(up bool) {
	starts, row := f.rows()
	target := row + 1
	if up {
		target = row - 1
	}
	if target < 0 || target >= len(starts) {
		return
	}
	if f.goal == 0 {
		f.goal = 1 + lipgloss.Width(strings.ReplaceAll(f.value[starts[row]:f.cursor], "\t", "    "))
	}
	col := f.goal - 1
	f.cursor = starts[target]
	for f.cursor < len(f.value) {
		g, w := nextCell(f.value[f.cursor:])
		if g == "\n" || w > col || (target+1 < len(starts) && f.cursor+len(g) >= starts[target+1]) {
			break
		}
		col -= w
		f.cursor += len(g)
	}
}

func (f *textField) view(width int, placeholder string, focused bool) string {
	if f.width != width {
		f.width, f.goal = width, 0
	}
	if f.value == "" && !focused {
		return muted.Render(truncate(placeholder, width))
	}
	starts, row := f.rows()
	lines := make([]string, len(starts))
	for i, start := range starts {
		end := len(f.value)
		if i+1 < len(starts) {
			end = starts[i+1]
		}
		line := strings.TrimSuffix(f.value[start:end], "\n")
		if focused && i == row {
			pos := f.cursor - start
			g, _ := nextCell(line[pos:])
			rest := line[pos+len(g):]
			if g == "" {
				g = " "
			}
			line = line[:pos] + lipgloss.NewStyle().Reverse(true).Render(g) + rest
		}
		lines[i] = line
	}
	return lipgloss.NewStyle().Width(width).Render(strings.Join(lines, "\n"))
}
