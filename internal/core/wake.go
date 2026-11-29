package core

import (
	"encoding/json"
	"time"
)

// Wake asks the PC to load the language model, so that the first question does not have to wait
// for it. It returns at once; the app is told with events when it started and how it ended:
//
//	{"t":"wake","e":"start"}
//	{"t":"wake","e":"done","ready":true,"ms":41250,"local":true}
//
// A long "ms" means the model had to be loaded. A PC agent that does not know the request yet
// answers with an error, which is reported as not ready and changes nothing.
func (c *Core) Wake() {
	c.mu.Lock()
	if c.waking {
		c.mu.Unlock()
		return
	}
	c.waking = true
	c.mu.Unlock()
	c.emit(map[string]any{"t": "wake", "e": "start"})
	go func() {
		began := time.Now()
		var a struct {
			Ready bool   `json:"ready"`
			Ms    int64  `json:"ms"`
			Local bool   `json:"local"`
			Error string `json:"error"`
		}
		b, err := c.PostJSON("/caduceus/wake", []byte("{}"))
		if err != nil {
			a.Error = err.Error()
		} else if json.Unmarshal(b, &a) != nil {
			a.Error = "the PC did not understand the request"
		}
		c.mu.Lock()
		c.waking = false
		c.mu.Unlock()
		c.emit(map[string]any{"t": "wake", "e": "done", "ready": a.Ready, "ms": a.Ms, "local": a.Local,
			"error": a.Error, "waited_ms": time.Since(began).Milliseconds()})
	}()
}
