package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	tb "gopkg.in/telebot.v3"
)

const (
	StateChoosing     = "CHOOSING"
	StateTypingReply  = "TYPING_REPLY"
	StateTypingChoice = "TYPING_CHOICE"

	BtnAge           = "Age"
	BtnFavColour     = "Favourite colour"
	BtnSiblings      = "Number of siblings"
	BtnSomethingElse = "Something else..."
	BtnDone          = "Done"
)

type Session struct {
	State         string            `json:"state"`
	UserData      map[string]string `json:"user_data"`
	PendingChoice string            `json:"pending_choice"`
}

type Store struct {
	mu    sync.RWMutex
	File  string
	Data  map[int64]*Session `json:"data"` // key: chatID
	dirty bool
}

func NewStore(file string) *Store {
	return &Store{
		File: file,
		Data: map[int64]*Session{},
	}
}

func (s *Store) Load() error {
	s.mu.Lock()
	defer s.mu.Unlock()

	f, err := os.Open(s.File)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer f.Close()

	dec := json.NewDecoder(f)
	if err := dec.Decode(&s.Data); err != nil {
		return err
	}
	return nil
}

func (s *Store) Save() error {
	s.mu.RLock()
	defer s.mu.RUnlock()

	tmp := s.File + ".tmp"
	if err := os.MkdirAll(filepath.Dir(s.File), 0o755); err != nil {
		return err
	}
	f, err := os.Create(tmp)
	if err != nil {
		return err
	}
	enc := json.NewEncoder(f)
	enc.SetIndent("", "  ")
	if err := enc.Encode(s.Data); err != nil {
		_ = f.Close()
		return err
	}
	_ = f.Close()
	return os.Rename(tmp, s.File)
}

func (s *Store) getSession(chatID int64) *Session {
	s.mu.Lock()
	defer s.mu.Unlock()
	if sess, ok := s.Data[chatID]; ok {
		return sess
	}
	sess := &Session{
		State:    StateChoosing,
		UserData: map[string]string{},
	}
	s.Data[chatID] = sess
	s.dirty = true
	return sess
}

func (s *Store) markDirty() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.dirty = true
}

func (s *Store) autoFlush(interval time.Duration, stop <-chan struct{}) {
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		select {
		case <-t.C:
			s.mu.RLock()
			d := s.dirty
			s.mu.RUnlock()
			if d {
				if err := s.Save(); err != nil {
					log.Printf("save error: %v", err)
				} else {
					s.mu.Lock()
					s.dirty = false
					s.mu.Unlock()
				}
			}
		case <-stop:
			return
		}
	}
}

func factsToStr(m map[string]string) string {
	if len(m) == 0 {
		return "\n\n"
	}
	lines := make([]string, 0, len(m))
	for k, v := range m {
		lines = append(lines, fmt.Sprintf("%s - %s", k, v))
	}
	return "\n" + strings.Join(lines, "\n") + "\n"
}

func main() {
	token := os.Getenv("TELEGRAM_TOKEN")
	if token == "" {
		log.Fatal("Please set TELEGRAM_TOKEN env var")
	}

	// local JSON persistence
	storePath := os.Getenv("STORE_PATH")
	if storePath == "" {
		storePath = "./data/conversation_store.json"
	}
	store := NewStore(storePath)
	if err := store.Load(); err != nil {
		log.Fatalf("load store: %v", err)
	}
	stop := make(chan struct{})
	go store.autoFlush(2*time.Second, stop)
	defer close(stop)

	pref := tb.Settings{
		Token:  token,
		Poller: &tb.LongPoller{Timeout: 15 * time.Second},
	}

	b, err := tb.NewBot(pref)
	if err != nil {
		log.Fatal(err)
	}

	// reply keyboard
	menu := &tb.ReplyMarkup{ResizeKeyboard: true, OneTimeKeyboard: true}
	btnAge := menu.Text(BtnAge)
	btnFav := menu.Text(BtnFavColour)
	btnSib := menu.Text(BtnSiblings)
	btnOther := menu.Text(BtnSomethingElse)
	btnDone := menu.Text(BtnDone)
	menu.Reply(
		menu.Row(btnAge, btnFav),
		menu.Row(btnSib, btnOther),
		menu.Row(btnDone),
	)

	removeKB := &tb.ReplyMarkup{RemoveKeyboard: true}

	reChoice := regexp.MustCompile(`^(?i)(Age|Favourite colour|Number of siblings)$`)
	reDone := regexp.MustCompile(`^(?i)Done$`)
	reSomethingElse := regexp.MustCompile(`^(?i)Something else\.\.\.$`)

	// /start
	b.Handle("/start", func(c tb.Context) error {
		chatID := c.Chat().ID
		s := store.getSession(chatID)

		reply := "Hi! My name is Doctor Botter."
		if len(s.UserData) > 0 {
			keys := make([]string, 0, len(s.UserData))
			for k := range s.UserData {
				keys = append(keys, k)
			}
			reply += fmt.Sprintf(" You already told me your %s. Why don't you tell me something more about yourself? Or change anything I already know.", strings.Join(keys, ", "))
		} else {
			reply += " I will hold a more complex conversation with you. Why don't you tell me something about yourself?"
		}
		s.State = StateChoosing
		store.markDirty()
		return c.Send(reply, menu)
	})

	// /show_data
	b.Handle("/show_data", func(c tb.Context) error {
		chatID := c.Chat().ID
		s := store.getSession(chatID)
		return c.Send(fmt.Sprintf("This is what you already told me: %s", factsToStr(s.UserData)))
	})

	// Главный обработчик текстов
	b.Handle(tb.OnText, func(c tb.Context) error {
		text := strings.TrimSpace(c.Text())
		chatID := c.Chat().ID
		s := store.getSession(chatID)

		// обработка Done в любом состоянии
		if reDone.MatchString(text) {
			// завершить диалог
			if s.PendingChoice != "" {
				s.PendingChoice = ""
			}
			msg := fmt.Sprintf("I learned these facts about you: %sUntil next time!", factsToStr(s.UserData))
			s.State = "" // конец
			store.markDirty()
			return c.Send(msg, removeKB)
		}

		switch s.State {
		case StateChoosing:
			switch {
			case reChoice.MatchString(text):
				choice := strings.ToLower(text)
				s.PendingChoice = choice
				var reply string
				if v, ok := s.UserData[choice]; ok && v != "" {
					reply = fmt.Sprintf("Your %s? I already know the following about that: %s", choice, v)
				} else {
					reply = fmt.Sprintf("Your %s? Yes, I would love to hear about that!", choice)
				}
				s.State = StateTypingReply
				store.markDirty()
				return c.Send(reply)

			case reSomethingElse.MatchString(text):
				s.State = StateTypingChoice
				store.markDirty()
				return c.Send(`Alright, please send me the category first, for example "Most impressive skill"`)

			default:
				// Подсказываем клавиатуру ещё раз
				return c.Send("Please choose one of the options or type \"Done\".", menu)
			}

		case StateTypingChoice:
			// пользователь прислал кастомную категорию
			s.PendingChoice = strings.TrimSpace(text)
			choiceLower := strings.ToLower(s.PendingChoice)
			var reply string
			if v, ok := s.UserData[choiceLower]; ok && v != "" {
				reply = fmt.Sprintf("Your %s? I already know the following about that: %s", choiceLower, v)
			} else {
				reply = fmt.Sprintf("Your %s? Yes, I would love to hear about that!", choiceLower)
			}
			s.State = StateTypingReply
			store.markDirty()
			return c.Send(reply)

		case StateTypingReply:
			// пользователь прислал значение для выбранной категории
			category := strings.ToLower(strings.TrimSpace(s.PendingChoice))
			if category == "" {
				// на всякий случай вернёмся в CHOOSING
				s.State = StateChoosing
				store.markDirty()
				return c.Send("Let's pick a category first.", menu)
			}
			value := strings.ToLower(strings.TrimSpace(text))
			if s.UserData == nil {
				s.UserData = map[string]string{}
			}
			s.UserData[category] = value
			s.PendingChoice = ""
			s.State = StateChoosing
			store.markDirty()

			reply := "Neat! Just so you know, this is what you already told me:" +
				factsToStr(s.UserData) +
				"You can tell me more, or change your opinion on something."
			return c.Send(reply, menu)

		default:
			// неактивное состояние — перезапустим выбор
			s.State = StateChoosing
			store.markDirty()
			return c.Send("Say /start to begin or choose an option.", menu)
		}
	})

	log.Println("Bot is up. Press Ctrl+C to stop.")
	b.Start()

	// финальная сохранка при выходе (если достигнем сюда)
	if err := store.Save(); err != nil {
		log.Printf("final save error: %v", err)
	}
}
