package pool

import (
	"testing"
)

type testItem struct {
	ID   int
	Name string
	Tags []string
	Meta map[string]string
}

func (t *testItem) Reset() {
	t.ID = 0
	t.Name = ""
	t.Tags = t.Tags[:0]
	clear(t.Meta)
}

func TestNew(t *testing.T) {
	if p := New[*testItem](); p == nil {
		t.Fatal("New returned nil")
	}
}

func TestGetReturnsNilZeroValue(t *testing.T) {
	p := New[*testItem]()

	result := p.Get()
	if result != nil {
		t.Errorf("expected nil, got %v", result)
	}
}
func TestPool_Get_WithFactory(t *testing.T) {
	testValue := 42
	p := New(func() *testItem {
		return &testItem{ID: testValue}
	})

	result := p.Get()
	if result == nil || result.ID != testValue {
		t.Errorf("expected=%d, got %v", testValue, result)
	}
}

func TestPutResetsObject(t *testing.T) {
	p := New(func() *testItem { return &testItem{} })

	item := p.Get()
	item.ID = 42
	item.Name = "test"
	item.Tags = append(item.Tags, "a", "b")
	item.Meta = map[string]string{"k": "v"}

	p.Put(item)

	if item.ID != 0 {
		t.Errorf("ID = %d, want 0", item.ID)
	}
	if item.Name != "" {
		t.Errorf("Name = %q, want empty", item.Name)
	}
	if len(item.Tags) != 0 {
		t.Errorf("len(Tags) = %d, want 0", len(item.Tags))
	}
	if len(item.Meta) != 0 {
		t.Errorf("len(Meta) = %d, want 0", len(item.Meta))
	}
}

func TestGetAfterPutIsClean(t *testing.T) {
	p := New(func() *testItem { return &testItem{} })

	item := p.Get()
	item.ID = 7
	item.Name = "dirty"
	p.Put(item)

	got := p.Get()
	if got.ID != 0 || got.Name != "" {
		t.Errorf("got dirty object: %+v", got)
	}
}

func TestPoolsAreIndependent(t *testing.T) {
	a := New(func() *testItem { return &testItem{ID: 1} })
	b := New(func() *testItem { return &testItem{ID: 2} })

	itemA := a.Get()
	itemB := b.Get()

	if itemA.ID == itemB.ID {
		t.Errorf("pools returned same object: %v", itemA)
	}
}
