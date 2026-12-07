package core

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"time"
)

// Messages the user might send next.
//
// After an answer the app may ask the PC for a few short messages its user could send next. The
// PC agent has the language model write them, when the model of the chat runs on that PC. The
// app is told with one event:
//
//	{"t":"suggest","run":"s7","list":["Show me an example","Why is that?"]}
//
// The list is empty when there is nothing to offer: the model is not on the PC, the PC agent is
// from before it knew the request, or the request failed. Nothing is told for a request that was
// stopped.

const suggestPath = "/caduceus/model/suggest"

// Suggest asks the PC for messages the user might send next. It returns at once. run names this
// request and comes back in the event. ask is passed on as it is: the model of the chat, whether
// the chat goes to the model alone, the user's last message, the answer, and how many are wanted.
// Asking again stops the request that is on its way.
func (c *Core) Suggest(run string, ask json.RawMessage) {
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
	c.mu.Lock()
	if c.suggestStop != nil {
		c.suggestStop()
	}
	c.suggestStop = cancel
	c.suggestRun = run
	c.mu.Unlock()
	go func() {
		list := c.suggestOnce(ctx, ask)
		c.mu.Lock()
		mine := c.suggestRun == run
		stopped := ctx.Err() == context.Canceled
		if mine {
			c.suggestStop, c.suggestRun = nil, ""
		}
		c.mu.Unlock()
		cancel()
		if mine && !stopped {
			c.emit(map[string]any{"t": "suggest", "run": run, "list": list})
		}
	}()
}

// SuggestStop gives up the request that is on its way, if any. The PC then stops the model, so
// that it is free at once for the message the user sends.
func (c *Core) SuggestStop() {
	c.mu.Lock()
	cancel := c.suggestStop
	c.suggestStop, c.suggestRun = nil, ""
	c.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

func (c *Core) suggestOnce(ctx context.Context, ask json.RawMessage) []string {
	none := []string{}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://"+Service+suggestPath, bytes.NewReader(ask))
	if err != nil {
		return none
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.httpc.Do(req)
	if err != nil {
		return none
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<16))
	var a struct {
		Suggestions []string `json:"suggestions"`
	}
	if resp.StatusCode/100 != 2 || json.Unmarshal(b, &a) != nil || a.Suggestions == nil {
		return none
	}
	return a.Suggestions
}
