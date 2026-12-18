package handler

import (
	"encoding/json"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/salman/knowledge-base/internal/service/deepresearch"
)

func isTerminalEvent(ev deepresearch.Event) bool {
	switch ev.Type {
	case deepresearch.EvComplete, deepresearch.EvError:
		return true
	case deepresearch.EvStatus:
		var d struct {
			Status string `json:"status"`
		}
		_ = json.Unmarshal(ev.Data, &d)
		return d.Status == "cancelled"
	}
	return false
}

// streamReport writes the replay, then live events (deduplicated by seq) until
// a terminal event, the client leaving, or the live channel closing. A closed
// channel does not prove the run finished (the runner drops slow subscribers),
// so refetch is consulted once for anything persisted after the last frame.
func streamReport(c *gin.Context, replay []deepresearch.Event, live <-chan deepresearch.Event, terminal bool, ping time.Duration, refetch func(after int) ([]deepresearch.Event, error)) {
	h := c.Writer.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-cache")
	h.Set("Connection", "keep-alive")
	h.Set("X-Accel-Buffering", "no")
	c.Status(200)
	c.Writer.Flush()

	lastSent := 0
	done := false
	write := func(ev deepresearch.Event) {
		if ev.Seq > 0 {
			if ev.Seq <= lastSent {
				return
			}
			lastSent = ev.Seq
		}
		b, err := json.Marshal(ev)
		if err != nil {
			return
		}
		c.Writer.WriteString("data: ")
		c.Writer.Write(b)
		c.Writer.WriteString("\n\n")
		c.Writer.Flush()
		if isTerminalEvent(ev) {
			done = true
		}
	}

	for _, ev := range replay {
		write(ev)
	}
	if terminal || done {
		return
	}

	var tick <-chan time.Time
	if ping > 0 {
		t := time.NewTicker(ping)
		defer t.Stop()
		tick = t.C
	}
	ctxDone := c.Request.Context().Done()
	for {
		select {
		case <-ctxDone:
			return
		case <-tick:
			c.Writer.WriteString(": ping\n\n")
			c.Writer.Flush()
		case ev, ok := <-live:
			if !ok {
				if refetch != nil {
					if evs, err := refetch(lastSent); err == nil {
						for _, e := range evs {
							write(e)
						}
					}
				}
				return
			}
			write(ev)
			if done {
				return
			}
		}
	}
}
