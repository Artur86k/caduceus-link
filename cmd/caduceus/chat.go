package main

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"strings"
	"time"

	"caduceus/internal/core"
)

type chatSink chan map[string]any

func (s chatSink) Event(j string) {
	var m map[string]any
	if json.Unmarshal([]byte(j), &m) == nil {
		select {
		case s <- m:
		default: // a reader that fell far behind loses events instead of stalling the link
		}
	}
}

func randomID() string {
	var b [16]byte
	rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

// clientChat sends one message to Hermes through the link and prints the answer as it arrives.
// It runs the same code the phone app runs.
func clientChat(args []string) error {
	fs := flag.NewFlagSet("client chat", flag.ExitOnError)
	dir := fs.String("dir", clientDir(), "settings folder")
	image := fs.String("image", "", "picture to send along")
	file := fs.String("file", "", "file to send along: a text, a PDF, anything")
	temporary := fs.Bool("temporary", false, "a chat that Hermes hides, runs without its notes about the user, and erases after the answer")
	cwd := fs.String("cwd", "", "working folder on the PC for the new session")
	session := fs.String("session", "", "continue this session instead of starting a new one")
	approve := fs.Bool("approve", false, "answer \"once\" when Hermes asks for approval; otherwise deny")
	speak := fs.String("speak", "", "also fetch the answer as speech into this file name, without extension")
	fs.Parse(args)
	text := strings.TrimSpace(strings.Join(fs.Args(), " "))
	if text == "" {
		return errors.New("give the message text")
	}

	events := make(chatSink, 4096)
	c := core.New(*dir, events)
	if err := c.Start(); err != nil {
		return err
	}
	defer c.Stop()

	// Wait for the link.
	deadline := time.After(60 * time.Second)
	for online := false; !online; {
		select {
		case e := <-events:
			if e["t"] == "state" {
				fmt.Fprintf(os.Stderr, "[link %v %v]\n", e["state"], e["detail"])
				online = e["state"] == core.StateOnline
			}
		case <-deadline:
			_, detail := c.State()
			return errors.New("could not connect: " + detail)
		}
	}

	// A temporary chat lives in the profile without notes about the user, and is born hidden.
	profile := ""
	if *temporary {
		profile = "clean"
	}
	with := func(p map[string]any) json.RawMessage {
		if profile != "" {
			p["profile"] = profile
		}
		b, _ := json.Marshal(p)
		return b
	}
	var sent []string // where on the PC the files of this message lie

	began := time.Now()
	sid := *session
	if sid == "" {
		p := map[string]any{"request_id": randomID(), "source": "gui"}
		if *temporary {
			p["hidden"] = true
			p["profile"] = profile
		}
		if *cwd != "" {
			p["cwd"] = *cwd
		}
		params, _ := json.Marshal(p)
		out, err := c.Call("session.create", params, time.Minute)
		if err != nil {
			return err
		}
		var r struct {
			SessionID string `json:"session_id"`
		}
		json.Unmarshal(out, &r)
		sid = r.SessionID
	} else {
		out, err := c.Call("session.resume", with(map[string]any{"session_id": sid}), 2*time.Minute)
		if err != nil {
			return err
		}
		var r struct {
			SessionID string `json:"session_id"`
		}
		json.Unmarshal(out, &r)
		sid = r.SessionID
	}
	fmt.Fprintf(os.Stderr, "[session %s]\n", sid)

	submit := map[string]any{"session_id": sid, "text": text, "submission_id": randomID()}
	if *image != "" {
		out, err := c.AttachFile(sid, *image, "")
		if err != nil {
			return err
		}
		var att map[string]any
		json.Unmarshal(out, &att)
		submit["attachments"] = []any{map[string]any{"path": att["path"], "mime": att["mime"]}}
		if p, _ := att["path"].(string); p != "" {
			sent = append(sent, p)
		}
	}
	if *file != "" {
		t0 := time.Now()
		out, err := c.AttachDocument(sid, *file, "", "", profile)
		if err != nil {
			return err
		}
		var att struct {
			Path string `json:"path"`
			Ref  string `json:"ref_text"`
		}
		json.Unmarshal(out, &att)
		fmt.Fprintf(os.Stderr, "[file sent in %.1f s, kept on the PC as %s]\n", time.Since(t0).Seconds(), att.Path)
		submit["text"] = att.Ref + "\n\n" + text
		sent = append(sent, att.Path)
	}
	if _, err := c.Call("prompt.submit", with(submit), time.Minute); err != nil {
		return err
	}
	if *temporary {
		defer func() {
			out, err := c.Call("session.resume", with(map[string]any{"session_id": sid, "omit_messages": true}), 2*time.Minute)
			var r struct {
				Revision   int64 `json:"revision"`
				Generation int64 `json:"execution_generation"`
			}
			if err == nil {
				json.Unmarshal(out, &r)
				_, err = c.Call("session.mutate", with(map[string]any{"session_id": sid, "request_id": randomID(),
					"expected_revision": r.Revision, "expected_generation": r.Generation, "operation": "delete", "payload": map[string]any{}}), time.Minute)
			}
			if err == nil {
				err = c.ForgetFiles(sent)
			}
			if err != nil {
				fmt.Fprintf(os.Stderr, "[the temporary chat was not erased: %v]\n", err)
			} else {
				fmt.Fprintf(os.Stderr, "[the temporary chat and %d file(s) sent to it were erased]\n", len(sent))
			}
		}()
	}

	var answer string
	first := true
	for done := false; !done; {
		var e map[string]any
		select {
		case e = <-events:
		case <-time.After(30 * time.Minute):
			return errors.New("no answer in 30 minutes")
		}
		if e["t"] == "state" {
			fmt.Fprintf(os.Stderr, "\n[link %v %v]\n", e["state"], e["detail"])
			if e["state"] == core.StateOffline {
				return errors.New("the connection dropped during the answer")
			}
			continue
		}
		ev, _ := e["e"].(map[string]any)
		if ev == nil {
			continue
		}
		if s, ok := ev["session_id"].(string); ok && s != sid {
			continue
		}
		pl, _ := ev["payload"].(map[string]any)
		switch ev["type"] {
		case "message.delta":
			if t, _ := pl["text"].(string); t != "" {
				if first {
					fmt.Fprintf(os.Stderr, "[first words after %.1f s]\n", time.Since(began).Seconds())
					first = false
				}
				fmt.Print(t)
			}
		case "tool.start":
			fmt.Fprintf(os.Stderr, "\n[tool %v]\n", pl["name"])
		case "approval.request":
			choice := "deny"
			if *approve {
				choice = "once"
			}
			b, _ := json.Marshal(pl)
			fmt.Fprintf(os.Stderr, "\n[approval asked: %s -> %s]\n", b, choice)
			params := with(map[string]any{"session_id": sid, "execution_generation": pl["execution_generation"],
				"prompt_id": pl["prompt_id"], "choice": choice})
			if _, err := c.Call("approval.respond", params, time.Minute); err != nil {
				fmt.Fprintf(os.Stderr, "[approval answer failed: %v]\n", err)
			}
		case "error":
			fmt.Fprintf(os.Stderr, "\n[error %v]\n", pl["message"])
		case "message.complete":
			answer, _ = pl["text"].(string)
			if first {
				fmt.Print(answer)
			}
			done = true
		}
	}
	fmt.Println()
	fmt.Fprintf(os.Stderr, "[done in %.1f s]\n", time.Since(began).Seconds())

	if *speak != "" && strings.TrimSpace(answer) != "" {
		file, err := c.Speak(answer, *speak)
		if err != nil {
			return err
		}
		fmt.Fprintf(os.Stderr, "[speech saved to %s]\n", file)
	}
	return nil
}
