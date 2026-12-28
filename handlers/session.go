package handlers

import (
	"context"
	"sync"

	"tg-bot-go/logger"

	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"
)

// A session's tail completes after every earlier update in the chat.
// The context belongs to the current preset, so a reset also cancels queued translations.
type session struct {
	ctx    context.Context
	cancel context.CancelFunc
	tail   chan struct{}
}

type sessionQueue struct {
	mu              sync.Mutex
	chats           map[int64]*session
	active, pending chan struct{}
	wg              sync.WaitGroup
}

func newSessionQueue(active, pending int) *sessionQueue {
	return &sessionQueue{
		chats:   make(map[int64]*session),
		active:  make(chan struct{}, active),
		pending: make(chan struct{}, pending),
	}
}

func (q *sessionQueue) submit(id int64, reset bool, fn func(context.Context)) <-chan struct{} {
	// Limit the backlog independently of active calls. Waiting for one's own
	// chat must not occupy a worker needed by a different chat.
	q.pending <- struct{}{}
	q.mu.Lock()
	s := q.chats[id]
	if s == nil {
		s = &session{}
		q.chats[id] = s
	}
	if s.ctx == nil || reset {
		if s.cancel != nil {
			s.cancel()
		}
		s.ctx, s.cancel = context.WithCancel(context.Background())
	}
	ctx, prev, done := s.ctx, s.tail, make(chan struct{})
	s.tail = done
	q.wg.Add(1)
	q.mu.Unlock()
	go func() {
		defer q.wg.Done()
		defer func() {
			if recover() != nil {
				logger.LogRuntime("Recovered from panic in update handler")
			}
			<-q.active
			q.mu.Lock()
			if s.tail == done {
				s.cancel()
				delete(q.chats, id)
			}
			close(done)
			q.mu.Unlock()
			<-q.pending
		}()
		if prev != nil {
			<-prev
		}
		q.active <- struct{}{}
		fn(ctx)
	}()
	return done
}

// Submit registers updates in Telegram arrival order. Call Wait after the last submission.
func (h *Handler) Submit(update tgbotapi.Update) <-chan struct{} {
	if m := update.Message; m != nil && m.Chat != nil {
		cmd := commandOf(m.Text)
		_, preset := lookupPreset(cmd)
		return h.sessions.submit(m.Chat.ID, cmd == "/clear" || preset, func(ctx context.Context) {
			h.handleMessage(ctx, update)
		})
	}
	if cb := update.CallbackQuery; cb != nil && cb.Message != nil && cb.Message.Chat != nil {
		_, preset := lookupPreset(cb.Data)
		return h.sessions.submit(cb.Message.Chat.ID, preset, func(context.Context) {
			h.handleCallback(update)
		})
	}
	done := make(chan struct{})
	close(done)
	return done
}

func (h *Handler) Wait() { h.sessions.wg.Wait() }

// Synchronous entry points share the same ordering guarantees as the polling loop.
func (h *Handler) HandleMessage(update tgbotapi.Update)  { <-h.Submit(update) }
func (h *Handler) HandleCallback(update tgbotapi.Update) { <-h.Submit(update) }
