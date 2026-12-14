package main

import (
	"cmp"
	"fmt"
	"io"
	"slices"
	"strings"
)

const maxTaskSuggestions = 5

// suggestTasks returns up to 5 task IDs from ids that closely match query via
// case-insensitive exact/basename match, prefix match, path segment match,
// Levenshtein distance <= 2 (on the full task ID or final '/'-delimited
// segment), or case-insensitive substring match, along with the count of
// additional matching tasks omitted by the cap. Results are deduplicated and
// ordered deterministically by match quality then alphabetically.
func suggestTasks(query string, ids []string) (shown []string, extra int) {
	if query == "" || len(ids) == 0 {
		return nil, 0
	}

	q := strings.ToLower(query)
	qRunes := []rune(q)
	maxDist := 2
	switch len(qRunes) {
	case 0, 1:
		maxDist = 0
	case 2:
		maxDist = 1
	}

	type candidate struct {
		tier int
		dist int
		id   string
	}

	seen := make(map[string]struct{}, len(ids))
	var matches []candidate

	for _, id := range ids {
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}

		idLower := strings.ToLower(id)
		baseLower := lastSegment(idLower)

		switch {
		case idLower == q:
			matches = append(matches, candidate{tier: 0, id: id})
		case baseLower == q:
			matches = append(matches, candidate{tier: 1, id: id})
		case strings.HasPrefix(idLower, q):
			matches = append(matches, candidate{tier: 2, id: id})
		case baseLower != idLower && strings.HasPrefix(baseLower, q):
			matches = append(matches, candidate{tier: 3, id: id})
		case hasPathSegment(idLower, q):
			matches = append(matches, candidate{tier: 4, id: id})
		default:
			fullDist := -1
			baseDist := -1
			if maxDist > 0 {
				fullDist = levenshtein(q, idLower)
				if baseLower != idLower {
					baseDist = levenshtein(q, baseLower)
				}
			}
			switch {
			case fullDist == 1:
				matches = append(matches, candidate{tier: 5, dist: fullDist, id: id})
			case baseDist == 1:
				matches = append(matches, candidate{tier: 6, dist: baseDist, id: id})
			case fullDist > 0 && fullDist <= maxDist:
				matches = append(matches, candidate{tier: 7, dist: fullDist, id: id})
			case strings.Contains(idLower, q):
				matches = append(matches, candidate{tier: 8, id: id})
			case baseDist > 0 && baseDist <= maxDist:
				matches = append(matches, candidate{tier: 9, dist: baseDist, id: id})
			}
		}
	}

	if len(matches) == 0 {
		return nil, 0
	}

	slices.SortFunc(matches, func(a, b candidate) int {
		return cmp.Or(
			cmp.Compare(a.tier, b.tier),
			cmp.Compare(a.dist, b.dist),
			cmp.Compare(a.id, b.id),
		)
	})

	if len(matches) > maxTaskSuggestions {
		extra = len(matches) - maxTaskSuggestions
		matches = matches[:maxTaskSuggestions]
	}
	out := make([]string, len(matches))
	for i, m := range matches {
		out[i] = m.id
	}
	return out, extra
}

func lastSegment(id string) string {
	if i := strings.LastIndexByte(id, '/'); i >= 0 {
		return id[i+1:]
	}
	return id
}

func hasPathSegment(id, seg string) bool {
	if !strings.Contains(id, "/") {
		return false
	}
	for part := range strings.SplitSeq(id, "/") {
		if part == seg {
			return true
		}
	}
	return false
}

func levenshtein(a, b string) int {
	ra, rb := []rune(a), []rune(b)
	if len(ra) == 0 {
		return len(rb)
	}
	if len(rb) == 0 {
		return len(ra)
	}
	prev := make([]int, len(rb)+1)
	curr := make([]int, len(rb)+1)
	for j := range prev {
		prev[j] = j
	}
	for i, ca := range ra {
		curr[0] = i + 1
		for j, cb := range rb {
			cost := 0
			if ca != cb {
				cost = 1
			}
			curr[j+1] = min(prev[j+1]+1, curr[j]+1, prev[j]+cost)
		}
		prev, curr = curr, prev
	}
	return prev[len(rb)]
}

func writeUnknownTask(w io.Writer, label, query string, ids []string) {
	fmt.Fprintf(w, "run: %s %q\n", label, query)
	if suggestions, extra := suggestTasks(query, ids); len(suggestions) > 0 {
		fmt.Fprintln(w, "did you mean:")
		for _, s := range suggestions {
			fmt.Fprintf(w, "  %s\n", s)
		}
		if extra > 0 {
			fmt.Fprintf(w, "  ... and %d more (run 'run -list' to see all tasks)\n", extra)
			return
		}
	}
	fmt.Fprintln(w, "run 'run -list' to see all available tasks")
}
