package tabs

import "testing"

func TestTabsNavigationAndBar(t *testing.T) {
	var m Manager
	for _, id := range []string{"a", "b", "c", "d", "e"} {
		m.Add(&Tab{ID: id})
	}
	if m.Active().ID != "e" {
		t.Fatal("add should activate")
	}
	m.Next()
	if m.Active().ID != "a" {
		t.Fatal("wrap")
	}
	m.Prev()
	if m.Active().ID != "e" {
		t.Fatal("prev wrap")
	}
	w := func(*Tab) int { return 10 }
	items, left, right := m.BarLayout(100, w)
	if len(items) != 5 || left || right {
		t.Fatalf("fits: %v %v %v", items, left, right)
	}
	items, left, right = m.BarLayout(32, w) // 30 usable: 3 tabs
	if len(items) != 3 || !left || right || items[len(items)-1].Index != 4 {
		t.Fatalf("overflow: %+v %v %v", items, left, right)
	}
	m.SetActive(0)
	items, left, right = m.BarLayout(32, w)
	if items[0].Index != 0 || left || !right {
		t.Fatalf("scroll back: %+v %v %v", items, left, right)
	}
	m.Remove("a")
	if m.Active().ID != "b" || m.Len() != 4 {
		t.Fatalf("remove active: %s", m.Active().ID)
	}
	m.SetActive(3)
	m.Remove("b")
	if m.Active().ID != "e" {
		t.Fatalf("remove before active: %s", m.Active().ID)
	}
}
