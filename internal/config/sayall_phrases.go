package config

import "strings"

// DefaultSayAllSnippets returns the 12 built-in AI collaboration phrases from
// GetSayAll/sayall-market/common-phrases/built-in.md, ready for one-click import
// without overwriting user-authored snippets.
func DefaultSayAllSnippets() []Snippet {
	return []Snippet{
		{Trigger: "好的", Text: "好的"},
		{Trigger: "继续", Text: "继续"},
		{Trigger: "看不懂", Text: "看不懂，说清楚一点"},
		{Trigger: "按你的来", Text: "按照你的意思做"},
		{Trigger: "补充", Text: "你的思路可以，按照你的思路来，但是我补充一点："},
		{Trigger: "不对吧", Text: "不对吧？为什么？"},
		{Trigger: "其他方案", Text: "还有没有别的方案？"},
		{Trigger: "你会怎么选", Text: "如果是你，你会怎么选？"},
		{Trigger: "总结结论", Text: "总结一下我们刚才的结论"},
		{Trigger: "先说怎么做", Text: "先别做，告诉我你准备怎么做"},
		{Trigger: "重新考虑", Text: "你给的方案都不接受，重新考虑"},
		{Trigger: "确认", Text: "确认"},
	}
}

// MergeSayAllSnippets appends missing built-in SayAll phrases onto existing
// user snippets, matching by trigger or exact text so duplicates are avoided.
func MergeSayAllSnippets(existing []Snippet) ([]Snippet, int) {
	seenTrigger := make(map[string]bool, len(existing))
	seenText := make(map[string]bool, len(existing))
	for _, item := range existing {
		seenTrigger[strings.ToLower(strings.TrimSpace(item.Trigger))] = true
		seenText[strings.TrimSpace(item.Text)] = true
	}
	out := make([]Snippet, len(existing), len(existing)+12)
	copy(out, existing)
	added := 0
	for _, item := range DefaultSayAllSnippets() {
		tKey := strings.ToLower(strings.TrimSpace(item.Trigger))
		xKey := strings.TrimSpace(item.Text)
		if seenTrigger[tKey] || seenText[xKey] {
			continue
		}
		out = append(out, item)
		seenTrigger[tKey] = true
		seenText[xKey] = true
		added++
	}
	return out, added
}
