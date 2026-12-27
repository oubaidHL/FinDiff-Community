// SPDX-License-Identifier: AGPL-3.0-only

package ai

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/networkini/findiff/backend/internal/adapters/common"
)

type ProfileSuggestion struct {
	BusinessLabel    string `json:"business_label"`
	CategoryPosition string `json:"category_position"`
	Description      string `json:"description"`
}

const autoProfileSystemPrompt = `You are a database documentation assistant for a financial institution.
Analyze the given SQL table name, column names, and a few sample rows.
Return ONLY a JSON object (no markdown, no explanation) with exactly these keys:
"business_label" (a short human-readable name for the table),
"category_position" (a business category like "Interest Rates", "Risk Scoring", "Workflows"),
"description" (a single sentence explaining what this table controls).
The JSON keys themselves must stay exactly as given in English, but the
text values you write for them should be in the requested language.`

// AutoProfileTable sends up to 5 sample rows of an unmapped table to the
// configured LLM and asks for a suggested business_label/category/
// description — the spec's "Auto-Profile with AI" feature. The suggestion is
// always surfaced to the user for approval (is_ai_generated=true on save),
// never applied automatically. language is a UI language code (e.g. "en",
// "fr") controlling what language the suggested text is written in.
func (svc *Service) AutoProfileTable(ctx context.Context, tableName string, columns []string, sampleRows []map[string]interface{}, language string) (*ProfileSuggestion, error) {
	client, err := svc.BuildClient(ctx)
	if err != nil {
		return nil, err
	}

	if len(sampleRows) > 5 {
		sampleRows = sampleRows[:5]
	}
	normalizedRows := make([]map[string]string, len(sampleRows))
	for i, row := range sampleRows {
		normalizedRows[i] = common.NormalizeRow(row)
	}
	samplesJSON, err := json.MarshalIndent(normalizedRows, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("encoding sample rows: %w", err)
	}

	userPrompt := fmt.Sprintf("Table: %s\nColumns: %s\nSample rows:\n%s", tableName, strings.Join(columns, ", "), samplesJSON)
	systemPrompt := autoProfileSystemPrompt + "\n" + languageInstruction(language)

	response, err := client.Complete(ctx, systemPrompt, userPrompt)
	if err != nil {
		return nil, fmt.Errorf("calling LLM: %w", err)
	}

	var suggestion ProfileSuggestion
	if err := json.Unmarshal([]byte(extractJSON(response)), &suggestion); err != nil {
		return nil, fmt.Errorf("could not parse LLM response as JSON: %w (raw response: %s)", err, response)
	}
	return &suggestion, nil
}

// extractJSON pulls the first {...} block out of a response, since local
// models in particular often wrap JSON in markdown fences or add a sentence
// of preamble despite being asked not to.
func extractJSON(s string) string {
	start := strings.Index(s, "{")
	end := strings.LastIndex(s, "}")
	if start == -1 || end == -1 || end < start {
		return s
	}
	return s[start : end+1]
}
