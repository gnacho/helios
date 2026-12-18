package hub

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// PushPath is where a hub receives summaries.
const PushPath = "/api/hub/push"

// Send posts one summary to a hub. The installation opens the connection, so
// this works from a network that accepts no inbound traffic and needs no extra
// listening port.
func Send(ctx context.Context, client *http.Client, hubURL, token string, s *Summary) error {
	if s == nil {
		return fmt.Errorf("no hay resumen que enviar")
	}
	if strings.TrimSpace(hubURL) == "" || strings.TrimSpace(token) == "" {
		return fmt.Errorf("falta la URL del hub o el token de push")
	}
	if client == nil {
		client = &http.Client{Timeout: 10 * time.Second}
	}
	body, err := json.Marshal(s)
	if err != nil {
		return err
	}
	if len(body) > maxSummaryBytes {
		return fmt.Errorf("el resumen ocupa %d bytes y el máximo es %d", len(body), maxSummaryBytes)
	}
	url := strings.TrimRight(hubURL, "/") + PushPath
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")

	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	// Drain a little so the connection can be reused between ticks.
	detail, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusAccepted {
		return fmt.Errorf("el hub respondió %d: %s", resp.StatusCode, strings.TrimSpace(string(detail)))
	}
	return nil
}
