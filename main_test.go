package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// --- helpers ---

func tmpFile(t *testing.T) string {
	dir := t.TempDir()
	return filepath.Join(dir, "store.json")
}

// --- tests ---

func TestFactsToStr(t *testing.T) {
	tests := []struct {
		name string
		data map[string]string
		want string
	}{
		{"empty", map[string]string{}, "\n\n"},
		{"one", map[string]string{"age": "25"}, "\nage - 25\n"},
		{"two", map[string]string{"age": "25", "color": "blue"}, ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := factsToStr(tt.data)
			if tt.want != "" && got != tt.want {
				t.Errorf("factsToStr() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestStore_CreateLoadSave(t *testing.T) {
	path := tmpFile(t)
	store := NewStore(path)

	// пустое сохранение
	if err := store.Save(); err != nil {
		t.Fatalf("save: %v", err)
	}

	// добавим пользователя
	s := store.getSession(123)
	s.UserData["age"] = "25"
	store.markDirty()
	if err := store.Save(); err != nil {
		t.Fatalf("save: %v", err)
	}

	// проверим, что сохранилось
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("store file is empty")
	}

	// загрузим в новый Store
	store2 := NewStore(path)
	if err := store2.Load(); err != nil {
		t.Fatalf("load: %v", err)
	}

	if len(store2.Data) != 1 {
		t.Fatalf("expected 1 record, got %d", len(store2.Data))
	}
	s2 := store2.Data[123]
	if s2.UserData["age"] != "25" {
		t.Errorf("unexpected value: %v", s2.UserData["age"])
	}
}

func TestStore_AutoFlush(t *testing.T) {
	path := tmpFile(t)
	store := NewStore(path)
	s := store.getSession(1)
	s.UserData["a"] = "b"
	store.markDirty()

	stop := make(chan struct{})
	go store.autoFlush(200*time.Millisecond, stop)

	time.Sleep(300 * time.Millisecond)
	close(stop)

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if !json.Valid(data) {
		t.Errorf("store file is not valid JSON: %s", data)
	}
}

func TestGetSessionCreatesNew(t *testing.T) {
	store := NewStore(tmpFile(t))
	s1 := store.getSession(42)
	if s1 == nil {
		t.Fatal("expected new session, got nil")
	}
	if s1.State != StateChoosing {
		t.Errorf("expected default state %q, got %q", StateChoosing, s1.State)
	}
	if len(s1.UserData) != 0 {
		t.Errorf("expected empty user data, got %v", s1.UserData)
	}
}

func TestMarkDirtyAndSave(t *testing.T) {
	store := NewStore(tmpFile(t))
	store.markDirty()
	if !store.dirty {
		t.Error("expected dirty flag set")
	}
	if err := store.Save(); err != nil {
		t.Errorf("save error: %v", err)
	}
}
