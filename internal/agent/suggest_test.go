package agent

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
)

func TestSuggestTarget(t *testing.T) {
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte(`{"data":[]}`)) }))
	defer up.Close()
	rt := http.DefaultTransport
	ctx := context.Background()
	cloud := `{"model":{"base_url":"https://api.example.com/v1","default":"cloud-big"},"custom_providers":[
		{"base_url":"http://127.0.0.1:1/v1","model":"asleep"},
		{"base_url":"` + up.URL + `/v1","model":"q4"}]}`
	local := `{"model":{"base_url":"http://127.0.0.1:47831/v1","default":"mine"},"custom_providers":[{"base_url":"` + up.URL + `/v1","model":"q4"}]}`

	// The answer came from a model in the cloud: nobody is asked.
	if _, _, ok := suggestTarget(ctx, rt, []byte(cloud), suggestAsk{Model: "cloud-big"}); ok {
		t.Fatal("a cloud model must not be asked")
	}
	// Nor is the model on this PC asked in its place, which might have to be loaded for it.
	if _, _, ok := suggestTarget(ctx, rt, []byte(local), suggestAsk{Model: "cloud-big"}); ok {
		t.Fatal("another model must not stand in for the chat's own")
	}
	// A phone that does not say which model wrote the answer gets nothing.
	if _, _, ok := suggestTarget(ctx, rt, []byte(local), suggestAsk{}); ok {
		t.Fatal("no model named: nobody is to be asked")
	}
	// The model of Hermes, on this PC.
	if base, model, ok := suggestTarget(ctx, rt, []byte(local), suggestAsk{Model: "mine"}); !ok || base != "http://127.0.0.1:47831/v1" || model != "mine" {
		t.Fatalf("local default: %q %q %v", base, model, ok)
	}
	// Another model on this PC, picked in the app for the chat.
	for _, config := range []string{local, cloud} {
		if base, model, ok := suggestTarget(ctx, rt, []byte(config), suggestAsk{Model: "q4"}); !ok || base != up.URL+"/v1" || model != "q4" {
			t.Fatalf("picked local model: %q %q %v", base, model, ok)
		}
	}
	// A chat with the model alone: the server such a chat uses.
	if base, model, ok := suggestTarget(ctx, rt, []byte(cloud), suggestAsk{Direct: true}); !ok || base != up.URL+"/v1" || model != "q4" {
		t.Fatalf("model alone: %q %q %v", base, model, ok)
	}
	// And none when there is no such server.
	if _, _, ok := suggestTarget(ctx, rt, []byte(`{"model":"cloud-big"}`), suggestAsk{Direct: true}); ok {
		t.Fatal("no local server: nobody is to be asked")
	}
}

func TestSuggestLines(t *testing.T) {
	cases := []struct {
		text  string
		count int
		want  []string
	}{
		{"What causes PAPR?\n\nHow does the cyclic prefix work?\n\nCompare OFDM with single carrier", 3,
			[]string{"What causes PAPR?", "How does the cyclic prefix work?", "Compare OFDM with single carrier"}},
		{"suggestions:\nYes please write that check\nHere is my script", 3, []string{"Yes please write that check", "Here is my script"}},
		{"suggestions here is the relevant part\n1. \"Show me an example\"\n- Make it shorter\n* **Why is that?**", 4,
			[]string{"here is the relevant part", "Show me an example", "Make it shorter", "Why is that?"}},
		{"one\ntwo\nthree\nfour\nfive", 3, []string{"one", "two", "three"}},
		{"Same thing\nsame thing\nOther", 3, []string{"Same thing", "Other"}},
		{"<think>the user might\nask more</think>\nДа, оформите заказ\n«А какие способы оплаты?»", 3, []string{"Да, оформите заказ", "А какие способы оплаты?"}},
		{strings.Repeat("far too long ", 10) + "\nShort one", 3, []string{"Short one"}},
		{"", 3, []string{}},
		{"<think>never came to an end", 3, []string{}},
	}
	for _, c := range cases {
		if got := suggestLines(c.text, c.count); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%q: got %q, want %q", c.text, got, c.want)
		}
	}
}

func TestClip(t *testing.T) {
	if got := clip("  short  ", 5, 5); got != "short" {
		t.Errorf("short text: %q", got)
	}
	if got := clip("abcdefghij", 3, 0); got != "abc [...]" {
		t.Errorf("head only: %q", got)
	}
	if got := clip("abcdefghij", 2, 3); got != "ab\n[...]\nhij" {
		t.Errorf("head and tail: %q", got)
	}
	if got := clip("абвгдеёжзи", 2, 2); got != "аб\n[...]\nзи" {
		t.Errorf("letters, not bytes: %q", got)
	}
}

func TestSuggestBody(t *testing.T) {
	var body struct {
		Model     string `json:"model"`
		Stream    bool   `json:"stream"`
		MaxTokens int    `json:"max_tokens"`
		Effort    string `json:"reasoning_effort"`
		Messages  []struct {
			Role    string `json:"role"`
			Content string `json:"content"`
		} `json:"messages"`
	}
	ask := suggestAsk{User: "Explain OFDM", Answer: strings.Repeat("a", 5000) + " Shall I go on?"}
	if err := json.Unmarshal(suggestBody("q4", ask, 3), &body); err != nil {
		t.Fatal(err)
	}
	if body.Model != "q4" || !body.Stream || body.MaxTokens != 120 || body.Effort != "none" || len(body.Messages) != 2 {
		t.Fatalf("request: %+v", body)
	}
	if !strings.Contains(body.Messages[0].Content, "Write 3 short messages") || body.Messages[0].Role != "system" {
		t.Errorf("rules: %q", body.Messages[0].Content)
	}
	said := body.Messages[1].Content
	if !strings.Contains(said, "Explain OFDM") || !strings.HasSuffix(said, "Shall I go on?") || len(said) > 3200 {
		t.Errorf("the exchange: %d letters, ends %q", len(said), said[len(said)-20:])
	}
}

func TestStreamedText(t *testing.T) {
	stream := "data: {\"choices\":[{\"delta\":{\"role\":\"assistant\"}}]}\n\n" +
		"data: {\"choices\":[{\"delta\":{\"content\":\"One\\n\"}}]}\n\n" +
		": a comment\n" +
		"data: {\"choices\":[{\"delta\":{\"content\":\"Two\"}}]}\n\n" +
		"data: {\"choices\":[],\"usage\":{\"completion_tokens\":4}}\n\n" +
		"data: [DONE]\n\n"
	if got := streamedText(strings.NewReader(stream)); got != "One\nTwo" {
		t.Errorf("got %q", got)
	}
}
