// SPDX-License-Identifier: AGPL-3.0-only

package ai

import "fmt"

// languageInstruction turns a UI language code (as sent by the frontend,
// matching its i18next language codes) into an instruction appended to a
// system prompt, so the AI Copilot answers in whatever language the user has
// the app set to. Unrecognized or empty codes default to English rather than
// failing — this is a nice-to-have, not something that should ever block a
// response.
func languageInstruction(code string) string {
	name := "English"
	switch code {
	case "fr":
		name = "French"
	case "en", "":
		name = "English"
	}
	return fmt.Sprintf("Respond in %s.", name)
}
