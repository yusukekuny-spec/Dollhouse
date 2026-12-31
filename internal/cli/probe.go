package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"dollhouse/engine/internal/adapter"
	"dollhouse/engine/internal/llama"
)

// sendTest asks the engine for one short answer. A health check is not enough:
// an engine can say it is healthy while its answers hang. The speed counts the
// whole request, so it is only a rough figure.
func sendTest(ctx context.Context, end adapter.Endpoint, model string) (tokensPerS float64, err error) {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	body, _ := json.Marshal(map[string]any{
		"model":                model,
		"messages":             []map[string]string{{"role": "user", "content": "Count from 1 to 30, separated by spaces. Write nothing else."}},
		"max_tokens":           512,
		"temperature":          0,
		"chat_template_kwargs": map[string]bool{"enable_thinking": false},
	})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, end.URL+"/v1/chat/completions", bytes.NewReader(body))
	if err != nil {
		return 0, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+end.Key)
	begin := time.Now()
	resp, err := llama.LocalClient.Do(req)
	if err != nil {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return 0, errors.New("the test message got no answer within 2 minutes")
		}
		return 0, fmt.Errorf("the test message failed: %w", err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return 0, fmt.Errorf("the test answer broke off: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		return 0, fmt.Errorf("the engine refused the test message (%s)", resp.Status)
	}
	var out struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
		Usage struct {
			Completion int `json:"completion_tokens"`
		} `json:"usage"`
	}
	if json.Unmarshal(raw, &out) != nil || len(out.Choices) == 0 {
		return 0, errors.New("the engine's answer to the test message could not be read")
	}
	// Any order or layout is fine; made-up or empty text is not.
	if text := out.Choices[0].Message.Content; !strings.Contains(text, "28") || !strings.Contains(text, "29") || !strings.Contains(text, "30") {
		return 0, errors.New("the engine answered the test message with something else than it was asked")
	}
	return float64(out.Usage.Completion) / time.Since(begin).Seconds(), nil
}
