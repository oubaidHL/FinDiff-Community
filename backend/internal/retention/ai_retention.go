// SPDX-License-Identifier: AGPL-3.0-only

package retention

import (
	"context"
	"fmt"
	"time"

	"github.com/networkini/findiff/backend/internal/ai"
	"github.com/networkini/findiff/backend/internal/store"
)

// AIPruneResult reports what PruneAIChat removed, mirroring PruneResult's
// shape for the same "show the operator what happened" purpose.
type AIPruneResult struct {
	RetentionDays        int
	ConversationsDeleted int
	AttachmentsDeleted   int
}

// PruneAIChat removes conversations (and their messages/attachments, files
// included) whose last activity is older than the configured retention
// window — the same window governs uploaded files, per the product
// requirement that attachments don't outlive the conversation they belong
// to. A conversation still being actively used never ages out, since the
// cutoff is against updated_at (last message time), not creation time.
func PruneAIChat(ctx context.Context, s *store.Store, aiSvc *ai.Service) (AIPruneResult, error) {
	days, err := aiSvc.ChatRetentionDays(ctx)
	if err != nil {
		return AIPruneResult{}, err
	}
	result := AIPruneResult{RetentionDays: days}
	cutoff := time.Now().UTC().AddDate(0, 0, -days)

	stale, err := s.ListStaleAIConversations(ctx, cutoff)
	if err != nil {
		return result, fmt.Errorf("listing stale AI conversations: %w", err)
	}

	for _, conv := range stale {
		attachments, err := s.ListAIAttachments(ctx, conv.ID)
		if err != nil {
			return result, fmt.Errorf("listing attachments for conversation %s: %w", conv.ID, err)
		}
		for _, a := range attachments {
			if err := aiSvc.DeleteAttachmentFile(a); err != nil {
				return result, fmt.Errorf("deleting attachment file for conversation %s: %w", conv.ID, err)
			}
			result.AttachmentsDeleted++
		}

		if err := s.DeleteAIConversation(ctx, conv.ID); err != nil {
			return result, fmt.Errorf("deleting conversation %s: %w", conv.ID, err)
		}
		result.ConversationsDeleted++
	}

	return result, nil
}
