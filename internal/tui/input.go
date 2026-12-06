package tui

import (
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"
)

// mouseAction is what a pointer event did. Bubble Tea v2 reports clicks,
// wheel turns, releases and motion as separate messages; the hit testing here
// reads them as one event, with a wheel turn counting as a press of a wheel
// button.
type mouseAction int

const (
	mousePress mouseAction = iota
	mouseRelease
	mouseMotion
)

type mouseEvent struct {
	X, Y   int
	Action mouseAction
	Button tea.MouseButton
}

func mouseEventFrom(msg tea.MouseMsg) (mouseEvent, bool) {
	mouse := msg.Mouse()
	event := mouseEvent{X: mouse.X, Y: mouse.Y, Button: mouse.Button}
	switch msg.(type) {
	case tea.MouseClickMsg, tea.MouseWheelMsg:
		event.Action = mousePress
	case tea.MouseReleaseMsg:
		event.Action = mouseRelease
	case tea.MouseMotionMsg:
		event.Action = mouseMotion
	default:
		return mouseEvent{}, false
	}
	return event, true
}

// textKey is the key press that types text, as a pointer action that stands
// in for a key uses it.
func textKey(text string) tea.KeyPressMsg {
	code, _ := utf8.DecodeRuneInString(text)
	return tea.KeyPressMsg{Code: code, Text: text}
}
