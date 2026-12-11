package cmd

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/spf13/cobra"
)

// sessionListEntry is one row of GET /api/sessions (a subset of the server's
// session.StateDescription).
type sessionListEntry struct {
	ID        string   `json:"id"`
	State     string   `json:"state"`
	Command   string   `json:"command"`
	Args      []string `json:"args"`
	Title     string   `json:"title"`
	CreatedAt string   `json:"created_at"`
}

// sessionListResponse mirrors the server's device-scoped list payload.
type sessionListResponse struct {
	Sessions []sessionListEntry `json:"sessions"`
}

// buildAgentListCmd creates `gotty list`.
//
// It is the only agent command that needs no session id: it asks the server
// for the alive sessions created by this device's client id. Web sessions and
// other devices' sessions are not shown — the server deliberately has no
// all-sessions list (ADR 0001/0003).
func buildAgentListCmd() *cobra.Command {
	var (
		server  string
		jsonOut bool
		timeout time.Duration
	)
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List the sessions created by this device",
		Long: "List the alive sessions this device created through the CLI.\n" +
			"The device is identified by ~/.gotty/client-id (GOTTY_CLIENT_ID\n" +
			"overrides it); sessions created from the web UI or by another\n" +
			"device are not listed, and the server has no all-sessions list.\n\n" +
			"Unlike every other agent command, `list` needs no --session.\n\n" +
			"Output: one row per session on a TTY, one JSON line otherwise or\n" +
			"with --json ({\"sessions\":[{...}]}).",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			clientID, err := ensureClientID()
			if err != nil {
				return err
			}
			client := &agentClient{
				base:      resolveServerURL(server),
				forceJSON: jsonOut,
				client:    &http.Client{Timeout: timeout},
				out:       cmd.OutOrStdout(),
				clientID:  clientID,
			}
			data, err := client.get(cmd.Context(), "/api/sessions", nil)
			if err != nil {
				return err
			}

			if client.forceJSON || !isTerminalWriter(client.out) {
				_, err = fmt.Fprintf(client.out, "%s\n", jsonCompact(data))
				return err
			}
			var resp sessionListResponse
			if err := json.Unmarshal(data, &resp); err != nil {
				return fmt.Errorf("invalid session list response: %w", err)
			}
			_, err = io.WriteString(client.out, formatSessionList(resp))
			return err
		},
	}
	flags := cmd.Flags()
	flags.StringVar(&server, "server", "", "GoTTY server URL (default $GOTTY_SERVER or http://127.0.0.1:9049)")
	flags.BoolVar(&jsonOut, "json", false, "Print one JSON line instead of the human table")
	flags.DurationVar(&timeout, "timeout", 10*time.Second, "HTTP timeout")
	return cmd
}

// formatSessionList renders the human table: id, state, then the title or the
// command line (whichever names the session better).
func formatSessionList(resp sessionListResponse) string {
	var b strings.Builder
	for _, e := range resp.Sessions {
		name := e.Title
		if name == "" {
			parts := append([]string{e.Command}, e.Args...)
			name = strings.TrimSpace(strings.Join(parts, " "))
		}
		if name == "" {
			name = "-"
		}
		fmt.Fprintf(&b, "%s  %-9s  %s\n", e.ID, e.State, name)
	}
	return b.String()
}

// isTerminalWriter reports whether w is a real TTY (the JSON-on-pipe rule).
func isTerminalWriter(w io.Writer) bool {
	f, ok := w.(*os.File)
	return ok && isTerminal(f)
}
