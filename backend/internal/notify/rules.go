// SPDX-License-Identifier: AGPL-3.0-only

package notify

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
)

const SettingsKeyRules = "alert_rules"

// AlertRule routes matching diff events to specific channels. Within one
// criterion any listed value matches (OR); across criteria all non-empty ones
// must match (AND). An empty criterion matches everything.
//
// Routing semantics, by design:
//   - no rules configured at all  -> every event goes to every enabled channel
//     (the behaviour before rules existed)
//   - rules configured            -> an event is sent only to the channels of
//     rules it matches; an event matching no enabled rule is not sent
//   - expected changes are never sent unless a matching rule sets IncludeExpected
type AlertRule struct {
	ID              string   `json:"id"`
	Name            string   `json:"name"`
	Enabled         bool     `json:"enabled"`
	DatabaseIDs     []string `json:"database_ids,omitempty"`
	TableNames      []string `json:"table_names,omitempty"`
	GroupIDs        []string `json:"group_ids,omitempty"`
	ChangeTypes     []string `json:"change_types,omitempty"`
	ChannelIDs      []string `json:"channel_ids,omitempty"` // empty = all enabled channels
	IncludeExpected bool     `json:"include_expected,omitempty"`
}

// EventContext is a payload plus the routing facts that are not part of the
// public webhook shape.
type EventContext struct {
	Payload    Payload
	DatabaseID string
	GroupID    string // table group id, "" when ungrouped
	Expected   bool
}

func containsFold(list []string, v string) bool {
	for _, x := range list {
		if strings.EqualFold(strings.TrimSpace(x), v) {
			return true
		}
	}
	return false
}

func (r AlertRule) matches(ev EventContext) bool {
	if !r.Enabled {
		return false
	}
	if len(r.DatabaseIDs) > 0 && !containsFold(r.DatabaseIDs, ev.DatabaseID) {
		return false
	}
	if len(r.TableNames) > 0 && !containsFold(r.TableNames, ev.Payload.TableRaw) {
		return false
	}
	if len(r.GroupIDs) > 0 && (ev.GroupID == "" || !containsFold(r.GroupIDs, ev.GroupID)) {
		return false
	}
	if len(r.ChangeTypes) > 0 && !containsFold(r.ChangeTypes, ev.Payload.ChangeType) {
		return false
	}
	return true
}

// routeEvent returns the IDs of the channels an event should reach. enabled is
// the set of enabled channel IDs; rules is every configured rule.
func routeEvent(ev EventContext, rules []AlertRule, enabled []string) []string {
	if len(rules) == 0 {
		if ev.Expected {
			return nil
		}
		return enabled
	}

	seen := map[string]bool{}
	var out []string
	add := func(id string) {
		if !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	for _, r := range rules {
		if !r.matches(ev) {
			continue
		}
		if ev.Expected && !r.IncludeExpected {
			continue
		}
		if len(r.ChannelIDs) == 0 {
			for _, id := range enabled {
				add(id)
			}
			continue
		}
		for _, id := range r.ChannelIDs {
			for _, e := range enabled {
				if e == id { // a rule may name a channel that is disabled or deleted; skip those
					add(id)
				}
			}
		}
	}
	return out
}

func (d *Dispatcher) LoadRules(ctx context.Context) ([]AlertRule, error) {
	raw, ok, err := d.store.GetSetting(ctx, SettingsKeyRules)
	if err != nil {
		return nil, err
	}
	if !ok || raw == "" {
		return []AlertRule{}, nil
	}
	var rules []AlertRule
	if err := json.Unmarshal([]byte(raw), &rules); err != nil {
		return nil, fmt.Errorf("parsing alert_rules setting: %w", err)
	}
	return rules, nil
}

func (d *Dispatcher) SaveRules(ctx context.Context, rules []AlertRule) error {
	raw, err := json.Marshal(rules)
	if err != nil {
		return fmt.Errorf("encoding alert_rules: %w", err)
	}
	return d.store.SetSetting(ctx, SettingsKeyRules, string(raw))
}
