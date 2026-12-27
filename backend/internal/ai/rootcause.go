// SPDX-License-Identifier: AGPL-3.0-only

package ai

import (
	"context"
	"fmt"
	"strings"

	"github.com/networkini/findiff/backend/internal/store"
)

const rootCauseSystemPrompt = `You are FinDiff's diagnostic assistant for a financial institution's database configuration.
You will be given a list of recent configuration change events (diff_events: INSERT/UPDATE/DELETE on monitored tables)
and recent system/application events (app_events: connection failures, job errors, webhook failures, logins).
Answer the user's question with a concise executive summary of the likely cause, referencing specific tables,
columns, and timestamps from the events provided. If the events don't contain enough information to answer
confidently, say so plainly rather than guessing.`

// maxContextEvents bounds how many rows get sent to the LLM, both to control
// cost/latency on cloud providers and to stay within a local model's context
// window.
const maxContextEvents = 50

// maxHistoryTurns bounds how many prior turns of a conversation are
// replayed into each new prompt — enough for real multi-turn context
// without the transcript itself eventually crowding out the event data.
const maxHistoryTurns = 20

// codeFormattingInstruction asks the model to use fenced code blocks for
// anything meant to be copy-pasted, so the frontend's markdown renderer can
// turn it into a proper code block with a one-click copy button instead of
// plain inline text.
const codeFormattingInstruction = "When your answer includes code, a shell/SQL command, or any text the user would want to copy verbatim, put it in a fenced code block (``` ... ```) with a language hint where applicable, rather than inline in a sentence."

// RootCauseChat answers a natural-language question ("why were loans
// auto-rejected after 2pm?") by feeding it a bounded window of recent
// diff_events and app_events — FinDiff's whole-app diagnostic trail, not
// just data changes — plus the conversation's own prior turns and any
// attached file content, to the configured LLM. language is a UI language
// code (e.g. "en", "fr") controlling what language the answer comes back in.
func (svc *Service) RootCauseChat(ctx context.Context, question string, diffEvents []store.DiffEvent, appEvents []store.AppEvent, history []store.AIMessage, attachmentContext []string, language string) (string, error) {
	client, err := svc.BuildClient(ctx)
	if err != nil {
		return "", err
	}
	system, user := buildRootCausePrompt(question, diffEvents, appEvents, history, attachmentContext, language)
	return client.Complete(ctx, system, user)
}

// RootCauseChatStream is RootCauseChat with incremental delivery: onDelta
// receives pieces of the answer as the provider produces them. Providers that
// cannot stream still work — the whole answer arrives as one piece.
func (svc *Service) RootCauseChatStream(ctx context.Context, question string, diffEvents []store.DiffEvent, appEvents []store.AppEvent, history []store.AIMessage, attachmentContext []string, language string, onDelta func(string)) (string, error) {
	client, err := svc.BuildClient(ctx)
	if err != nil {
		return "", err
	}
	system, user := buildRootCausePrompt(question, diffEvents, appEvents, history, attachmentContext, language)
	if sc, ok := client.(StreamingClient); ok {
		return sc.Stream(ctx, system, user, onDelta)
	}
	answer, err := client.Complete(ctx, system, user)
	if err == nil {
		onDelta(answer)
	}
	return answer, err
}

// buildRootCausePrompt assembles the bounded context window sent to the model.
func buildRootCausePrompt(question string, diffEvents []store.DiffEvent, appEvents []store.AppEvent, history []store.AIMessage, attachmentContext []string, language string) (system, user string) {
	if len(diffEvents) > maxContextEvents {
		diffEvents = diffEvents[:maxContextEvents]
	}
	if len(appEvents) > maxContextEvents {
		appEvents = appEvents[:maxContextEvents]
	}
	if len(history) > maxHistoryTurns {
		history = history[len(history)-maxHistoryTurns:]
	}

	var b strings.Builder
	b.WriteString("## Configuration change events (diff_events)\n")
	if len(diffEvents) == 0 {
		b.WriteString("(none)\n")
	}
	for _, e := range diffEvents {
		fmt.Fprintf(&b, "- [%s] %s on %s (category: %s) — old=%s new=%s\n",
			e.DetectedAt.Format("2006-01-02 15:04:05"), e.ChangeType, e.TableName, e.CategoryPosition, e.OldValuesJSON, e.NewValuesJSON)
	}

	b.WriteString("\n## System events (app_events)\n")
	if len(appEvents) == 0 {
		b.WriteString("(none)\n")
	}
	for _, e := range appEvents {
		fmt.Fprintf(&b, "- [%s] %s (%s, %s): %s\n", e.CreatedAt.Format("2006-01-02 15:04:05"), e.EventType, e.SourceModule, e.Severity, e.Message)
	}

	if len(attachmentContext) > 0 {
		b.WriteString("\n## Attached files\n")
		for _, a := range attachmentContext {
			b.WriteString(a)
			b.WriteString("\n")
		}
	}

	if len(history) > 0 {
		b.WriteString("\n## Conversation so far\n")
		for _, m := range history {
			fmt.Fprintf(&b, "%s: %s\n", m.Role, m.Content)
		}
	}

	fmt.Fprintf(&b, "\n## Question\n%s\n", question)

	systemPrompt := rootCauseSystemPrompt + "\n" + codeFormattingInstruction + "\n" + languageInstruction(language)
	return systemPrompt, b.String()
}
