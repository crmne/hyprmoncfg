package tui

import (
	"errors"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/crmne/hyprmoncfg/internal/profile"
)

func TestMouseEventFromFoldsBubbleTeaMouseMessages(t *testing.T) {
	for _, tc := range []struct {
		name string
		msg  tea.MouseMsg
		want mouseEvent
	}{
		{"click", tea.MouseClickMsg{X: 3, Y: 4, Button: tea.MouseLeft}, mouseEvent{X: 3, Y: 4, Action: mousePress, Button: tea.MouseLeft}},
		{"wheel", tea.MouseWheelMsg{X: 5, Y: 6, Button: tea.MouseWheelDown}, mouseEvent{X: 5, Y: 6, Action: mousePress, Button: tea.MouseWheelDown}},
		{"drag", tea.MouseMotionMsg{X: 7, Y: 8, Button: tea.MouseLeft}, mouseEvent{X: 7, Y: 8, Action: mouseMotion, Button: tea.MouseLeft}},
		{"release", tea.MouseReleaseMsg{X: 9, Y: 1, Button: tea.MouseLeft}, mouseEvent{X: 9, Y: 1, Action: mouseRelease, Button: tea.MouseLeft}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := mouseEventFrom(tc.msg)
			if !ok || got != tc.want {
				t.Fatalf("mouseEventFrom(%#v) = %#v, %v; want %#v", tc.msg, got, ok, tc.want)
			}
		})
	}
}

func TestTextKeyMatchesTypedKeys(t *testing.T) {
	for text, want := range map[string]string{"y": "y", "Y": "Y", " ": "space", "?": "?"} {
		if got := textKey(text).String(); got != want {
			t.Errorf("textKey(%q).String() = %q, want %q", text, got, want)
		}
	}
}

func TestViewUsesAltScreenAndCellMotionMouse(t *testing.T) {
	view := Model{styles: newStyles(), width: 80, height: 24}.View()
	if !view.AltScreen || view.MouseMode != tea.MouseModeCellMotion {
		t.Fatalf("view AltScreen=%v MouseMode=%v, want alt screen with cell motion", view.AltScreen, view.MouseMode)
	}
}

func TestPasteTypesIntoSaveNameAndFiltersProfiles(t *testing.T) {
	m := Model{
		styles:   newStyles(),
		height:   30,
		profiles: []profile.Profile{{Name: "Laptop Home"}, {Name: "Desk Dock"}},
	}
	updatedModel, _ := m.openSaveDialog()
	got := updatedModel.(*Model)
	got.saveDialog.Input.SetValue("")
	got.saveDialog.Filter = ""
	got.rebuildSaveList(false)

	next, _ := got.Update(tea.PasteMsg{Content: "Desk"})
	pasted := next.(Model)
	if value := pasted.saveDialog.Input.Value(); value != "Desk" {
		t.Fatalf("pasted name = %q, want Desk", value)
	}
	if pasted.saveDialog.Filter != "Desk" {
		t.Fatalf("filter = %q, want it to follow the pasted name", pasted.saveDialog.Filter)
	}
}

func TestPasteClearsNumericInputError(t *testing.T) {
	m := Model{styles: newStyles(), editOutputs: []editableOutput{{Name: "DP-1", Enabled: true}}}
	m.openNumericInput(numericInputInt, 0, "Position", "", "")
	m.input.Input.Err = errors.New("must be an integer")

	next, _ := m.Update(tea.PasteMsg{Content: "120"})
	pasted := next.(Model)
	if pasted.input.Input.Value() != "120" || pasted.input.Input.Err != nil {
		t.Fatalf("after paste value=%q err=%v, want 120 and no error", pasted.input.Input.Value(), pasted.input.Input.Err)
	}
}
