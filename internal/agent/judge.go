package agent

// Qualitative rules of the check tool (style, language, structure): the
// model judges them part by part, but a verdict stands only with a quote
// that is really in that part of the document. "Violated" needs a quote
// that shows the breach; something missing from a part proves nothing,
// since the rest of the document may have it.

import (
	"context"
	"fmt"
	"log/slog"
	"regexp"
	"strings"
)

const kindContent = "content"

// judgeable reports whether the model judges the rule by reading.
func (r checkRule) judgeable() bool {
	return r.Kind == kindContent && strings.TrimSpace(r.Rule) != ""
}

// opinion is a verified judgement of one part: the verdict (met or
// violated) with the quote that backs it.
type opinion struct {
	verdict string
	quote   string
	reason  string
	page    string
}

var pageMarker = regexp.MustCompile(`\[Page (\d+)\]`)

// normalizeQuote makes a quote and a text comparable: lower case, one space
// between words.
func normalizeQuote(s string) string {
	return strings.ToLower(strings.Join(strings.Fields(s), " "))
}

// quotePage returns the page of the [Page n] section of text that contains
// quote, or "" when the quote is in no single section or text has no
// markers before it. ok reports whether the quote is in text at all.
func quotePage(text, quote string) (page string, ok bool) {
	q := normalizeQuote(quote)
	if q == "" || !strings.Contains(normalizeQuote(pageMarker.ReplaceAllString(text, " ")), q) {
		return "", false
	}
	marks := pageMarker.FindAllStringSubmatchIndex(text, -1)
	start, cur := 0, ""
	for i := 0; i <= len(marks); i++ {
		end := len(text)
		if i < len(marks) {
			end = marks[i][0]
		}
		if strings.Contains(normalizeQuote(text[start:end]), q) {
			return cur, true
		}
		if i < len(marks) {
			start, cur = marks[i][1], text[marks[i][2]:marks[i][3]]
		}
	}
	return "", true
}

// parseOpinions reads the model's answer for one part and keeps the
// judgements of rules in ids that cite a quote found in text.
func parseOpinions(raw, text string, ids map[string]bool) (map[string]opinion, error) {
	var got map[string]struct {
		Verdict string `json:"verdict"`
		Quote   string `json:"quote"`
		Reason  string `json:"reason"`
	}
	if err := parseJSON(raw, '{', '}', &got); err != nil {
		return nil, err
	}
	out := map[string]opinion{}
	for id, g := range got {
		v := strings.ToLower(strings.TrimSpace(g.Verdict))
		if !ids[id] || (v != verdictMet && v != verdictViolated) {
			continue
		}
		page, ok := quotePage(text, g.Quote)
		if !ok {
			continue
		}
		out[id] = opinion{verdict: v, quote: strings.Join(strings.Fields(g.Quote), " "), reason: strings.TrimSpace(g.Reason), page: page}
	}
	return out, nil
}

// collectOpinions asks, part by part, for the judgements of the rules
// (keyed r1, r2, … by position in rules). unreadable counts the parts whose
// answer could not be read.
func (s *Server) collectOpinions(ctx context.Context, docID int64, name string, rules []checkRule, parts []string) (ops map[string][]opinion, unreadable int, err error) {
	ops = map[string][]opinion{}
	if len(rules) == 0 {
		return ops, 0, nil
	}
	ids := map[string]bool{}
	var rs strings.Builder
	for i, r := range rules {
		id := fmt.Sprintf("r%d", i+1)
		ids[id] = true
		fmt.Fprintf(&rs, "%s: %s\n", id, strings.Join(strings.Fields(r.Rule), " "))
	}
	list := rs.String()
	for i, p := range parts {
		label := fmt.Sprintf("Teil %d von %d", i+1, len(parts))
		raw, _, err := s.modelPart(ctx, extractKey(s.eng.ModelName(), "check_judge\n"+list, p), docID, func(ctx context.Context) (string, error) {
			return s.eng.CheckJudgePart(ctx, list, name, label, p)
		})
		if err != nil {
			return nil, 0, fmt.Errorf("document, part %d: %w", i+1, err)
		}
		got, err := parseOpinions(raw, p, ids)
		if err != nil {
			slog.Warn("agent: check: judgements not readable", "part", i+1, "err", err)
			unreadable++
			continue
		}
		for id, o := range got {
			ops[id] = append(ops[id], o)
		}
	}
	return ops, unreadable, nil
}

// judge decides a content rule from the verified judgements of the parts.
// Met needs a quote that shows it and none that contradicts it; violated
// needs a quote that shows the breach and none that shows compliance.
// Without a quote, or with quotes in both directions, it cannot tell.
func judge(ops []opinion, unreadable int) (verdict, reason, page string) {
	var met, violated []opinion
	for _, o := range ops {
		if o.verdict == verdictViolated {
			violated = append(violated, o)
		} else {
			met = append(met, o)
		}
	}
	describe := func(os []opinion) string {
		o := os[0]
		d := fmt.Sprintf("%q", o.quote)
		if o.page != "" {
			d += " (page " + o.page + ")"
		}
		if o.reason != "" {
			d += ": " + o.reason
		}
		return d
	}
	switch {
	case len(met) > 0 && len(violated) > 0:
		return verdictCannotTell, "judgements differ: met by " + describe(met) + "; violated by " + describe(violated), ""
	case len(violated) > 0:
		return verdictViolated, "judged by the model, quote checked: " + describe(violated), violated[0].page
	case len(met) > 0:
		return verdictMet, "judged by the model, quote checked: " + describe(met), met[0].page
	}
	if unreadable > 0 {
		return verdictCannotTell, fmt.Sprintf("no passage found that shows it; %d parts of the document could not be read", unreadable), ""
	}
	return verdictCannotTell, "no passage found that shows whether the rule is met; read the document", ""
}
