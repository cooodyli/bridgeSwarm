package swarm

import (
	"regexp"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"
)

var (
	copyPrefixRe = regexp.MustCompile(`^(.+)-\d+$`)
	donePrefixRe = regexp.MustCompile(`(?i)^(@[A-Za-z0-9_-]+[\s,:–—-]*)*(?:\*\*|\*|_|` + "`" + `)?\[done\](?:\*\*|\*|_|` + "`" + `)?`)
	stripDoneRe  = regexp.MustCompile(`(?i)^\s*(?:\*\*|\*|_|` + "`" + `)?\[done\](?:\*\*|\*|_|` + "`" + `)?[\s:,.–—-]*`)
)

func isNameRune(r rune) bool {
	return unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' || r == '-'
}

func namedToken(lowerText, lowerName string) bool {
	if lowerName == "" {
		return false
	}
	offset := 0
	for {
		idx := strings.IndexByte(lowerText[offset:], '@')
		if idx < 0 {
			return false
		}
		i := offset + idx
		offset = i + 1

		if i > 0 {
			prev, _ := utf8.DecodeLastRuneInString(lowerText[:i])
			if isNameRune(prev) {
				continue
			}
		}
		rest := lowerText[i+1:]
		if !strings.HasPrefix(rest, lowerName) {
			continue
		}
		after := rest[len(lowerName):]
		if len(after) == 0 {
			return true
		}
		next, _ := utf8.DecodeRuneInString(after)
		if !isNameRune(next) {
			return true
		}
	}
}

func matchesName(lowerText, lowerName string) bool {
	if namedToken(lowerText, lowerName) {
		return true
	}
	if m := copyPrefixRe.FindStringSubmatch(lowerName); len(m) == 2 {
		return namedToken(lowerText, m[1])
	}
	return false
}

// ParseMentions extracts all member names mentioned via @name (or copy prefix @prefix for <prefix>-<N>)
// and whether @all appears in text.
func ParseMentions(text string, memberNames []string) (mentions []string, all bool) {
	lower := strings.ToLower(text)
	all = namedToken(lower, "all")
	seen := make(map[string]struct{}, len(memberNames))
	for _, name := range memberNames {
		if name == "" {
			continue
		}
		if _, dup := seen[name]; dup {
			continue
		}
		if matchesName(lower, strings.ToLower(name)) {
			seen[name] = struct{}{}
			mentions = append(mentions, name)
		}
	}
	sort.Strings(mentions)
	return mentions, all
}

// MentionsMember reports whether text calls on memberName (by exact name, copy prefix, or @all).
func MentionsMember(text, memberName string) bool {
	lower := strings.ToLower(text)
	return matchesName(lower, strings.ToLower(memberName)) || namedToken(lower, "all")
}

// IsDoneMessage reports whether text carries a leading [done] marker (optionally preceded by @mentions),
// matching AGY hive.js semantics.
func IsDoneMessage(text string) bool {
	return donePrefixRe.MatchString(strings.TrimSpace(text))
}

// StripDonePrefix removes a leading [done] marker and its punctuation.
func StripDonePrefix(text string) string {
	return stripDoneRe.ReplaceAllString(text, "")
}

// ComputeMentionEdges builds the directed @mention graph from board messages.
func ComputeMentionEdges(msgs []BoardMessage, memberNames []string) []MentionEdge {
	var edges []MentionEdge
	for _, m := range msgs {
		if m.Control != nil {
			continue
		}
		mentions := m.Mentions
		all := m.All
		if len(mentions) == 0 && !all {
			mentions, all = ParseMentions(m.Text, memberNames)
		}
		isDone := IsDoneMessage(m.Text)
		if all {
			edges = append(edges, MentionEdge{
				From:   m.Agent,
				To:     "all",
				Seq:    m.Seq,
				All:    true,
				IsDone: isDone,
			})
		}
		for _, target := range mentions {
			if strings.EqualFold(target, m.Agent) {
				continue
			}
			edges = append(edges, MentionEdge{
				From:   m.Agent,
				To:     target,
				Seq:    m.Seq,
				IsDone: isDone,
			})
		}
	}
	return edges
}

// ResolveWakeTargets determines which non-killed members should be woken for a newly posted message.
// It resolves explicit @mentions, @all, and members parked with wake_mode == "any", excluding msg.Agent.
func ResolveWakeTargets(msg BoardMessage, members map[string]*MemberRecord) []WakeTarget {
	if msg.Control != nil || len(members) == 0 {
		return nil
	}
	names := make([]string, 0, len(members))
	for name := range members {
		names = append(names, name)
	}
	mentions := msg.Mentions
	all := msg.All
	if len(mentions) == 0 && !all {
		mentions, all = ParseMentions(msg.Text, names)
	}
	mentionedSet := make(map[string]struct{}, len(mentions))
	for _, n := range mentions {
		mentionedSet[n] = struct{}{}
	}

	var targets []WakeTarget
	for name, rec := range members {
		if rec == nil || rec.Killed || rec.Phase == "QUEUED" || strings.EqualFold(name, msg.Agent) {
			continue
		}
		_, isMentioned := mentionedSet[name]
		shouldWake := isMentioned || all || rec.WakeMode == WakeAny
		if !shouldWake {
			continue
		}
		targets = append(targets, WakeTarget{
			Name:           name,
			ThreadID:       rec.EffectiveThreadID(),
			ConversationID: rec.ConversationID,
			Driver:         rec.Driver,
			WakeMode:       rec.WakeMode,
		})
	}
	sort.Slice(targets, func(i, j int) bool {
		return targets[i].Name < targets[j].Name
	})
	return targets
}
