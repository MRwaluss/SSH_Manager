package layout

import (
	"testing"

	"github.com/ssh-manager/ssh-manager/internal/tui"
)

func TestRectsCoverArea(t *testing.T) {
	area := tui.Rect{X: 2, Y: 1, W: 101, H: 41}
	for _, k := range Kinds {
		m := New()
		m.Set(k, []string{"a", "b", "c", "d"})
		rs := m.Rects(area)
		if len(rs) != k.Count() {
			t.Fatalf("%s: %d rects", k, len(rs))
		}
		cells := 0
		for _, r := range rs {
			cells += r.W * r.H
		}
		if cells != area.W*area.H {
			t.Errorf("%s: rects cover %d cells, want %d", k, cells, area.W*area.H)
		}
	}
}

func TestSetDeduplicates(t *testing.T) {
	m := New()
	m.Set(Grid, []string{"a", "a", "b"})
	if m.Panes[0] != "a" || m.Panes[1] != "" || m.Panes[2] != "b" || m.Panes[3] != "" {
		t.Fatalf("%v", m.Panes)
	}
}

func TestMoveAndRemovePane(t *testing.T) {
	area := tui.Rect{W: 100, H: 40}
	m := New()
	m.Set(Grid, []string{"a", "b", "c", "d"})
	if !m.Move(area, Right) || m.Active != 1 {
		t.Fatalf("right -> %d", m.Active)
	}
	if !m.Move(area, Down) || m.Active != 3 {
		t.Fatalf("down -> %d", m.Active)
	}
	if m.Move(area, Right) {
		t.Fatal("no pane to the right")
	}
	m.RemovePane(1)
	if m.Kind != Three || len(m.Panes) != 3 || m.Panes[1] != "c" || m.ActiveTab() != "d" {
		t.Fatalf("after remove: %s %v active=%d", m.Kind, m.Panes, m.Active)
	}
	m.RemovePane(0)
	m.RemovePane(0)
	if m.Kind != Single || m.Panes[0] != "d" {
		t.Fatalf("%s %v", m.Kind, m.Panes)
	}
}

func TestShowAndMaximize(t *testing.T) {
	area := tui.Rect{W: 80, H: 24}
	m := New()
	m.Set(SideBySide, []string{"a", "b"})
	m.Show("b")
	if m.Active != 1 {
		t.Fatal("show existing should focus its pane")
	}
	m.Show("c")
	if m.Panes[1] != "c" {
		t.Fatal("show new should replace active pane")
	}
	m.ToggleMaximize()
	rs := m.Rects(area)
	if rs[1] != area || rs[0].W != 0 {
		t.Fatalf("maximize rects %v", rs)
	}
	m.ToggleMaximize()
	if m.Maximized {
		t.Fatal("restore")
	}
}

func TestDivider(t *testing.T) {
	area := tui.Rect{W: 100, H: 40}
	m := New()
	m.Set(Three, []string{"a", "b", "c"})
	if d := m.DividerAt(area, 50, 10); d != DividerX {
		t.Fatalf("x divider: %v", d)
	}
	if d := m.DividerAt(area, 70, 20); d != DividerY {
		t.Fatalf("y divider: %v", d)
	}
	if d := m.DividerAt(area, 20, 20); d != NoDivider {
		t.Fatalf("left column has no y divider: %v", d)
	}
	m.AdjustX(1)
	if m.RatioX != maxRatio {
		t.Fatal("clamp")
	}
}
