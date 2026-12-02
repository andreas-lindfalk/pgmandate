package day

import (
	"errors"
	"strings"
	"time"
)

// ideasMarker is the comment in the setup file under which the "Small
// ideas" mandate waits, commented out, for Maya to add it.
const ideasMarker = "# Small ideas:"

// stage fills in what the setup file leaves open: where the broker
// listens, the public half of its key, and the mandates' last days,
// counted from today. A mandate holds for at most 366 days.
func stage(template, brokerUrl, publicKey string, today time.Time) string {
	return strings.NewReplacer(
		"BROKER_URL", strings.TrimSuffix(brokerUrl, "/"),
		"BROKER_PUBLIC_KEY", publicKey,
		"UNTIL_A_YEAR", today.UTC().AddDate(0, 0, 360).Format(time.DateOnly),
		"UNTIL_TWO_WEEKS", today.UTC().AddDate(0, 0, 14).Format(time.DateOnly),
	).Replace(template)
}

// withIdeas is the file as Maya changes it in the morning: the "Small
// ideas" mandate added, and the agent live. Nothing else moves, the two
// other mandates least of all: a mandate whose terms change is revoked and
// granted anew, with its count at zero.
func withIdeas(file string) (string, error) {
	lines := strings.Split(file, "\n")
	on, found := false, false
	for i, line := range lines {
		switch {
		case strings.Contains(line, ideasMarker):
			on, found = true, true
		case on && strings.TrimSpace(line) == "":
			on = false
		case on:
			lines[i] = strings.Replace(line, "# ", "", 1)
		}
	}
	if !found {
		return "", errors.New("the setup file has no “Small ideas” block to add")
	}
	const practice = "    mode: dry_run                       # practice: what it proposes is recorded, never carried out\n    only_proposes: true\n"
	changed := strings.Join(lines, "\n")
	if !strings.Contains(changed, practice) {
		return "", errors.New("the setup file does not have the agent in a dry run as expected")
	}
	return strings.Replace(changed, practice, "    mode: live\n", 1), nil
}

// diff is the change from one text of the setup file to another, as the
// page shows it: the lines taken out, each after "- ", and the lines put
// in, each after "+ ", in the file's order. A comment that comes or goes is
// left out, since it changes nothing: a block Maya uncomments shows as the
// lines she added.
func diff(before, after string) string {
	a, b := strings.Split(before, "\n"), strings.Split(after, "\n")
	// common[i][j] is how many lines a[i:] and b[j:] share, in order.
	common := make([][]int, len(a)+1)
	for i := range common {
		common[i] = make([]int, len(b)+1)
	}
	for i := len(a) - 1; i >= 0; i-- {
		for j := len(b) - 1; j >= 0; j-- {
			if a[i] == b[j] {
				common[i][j] = common[i+1][j+1] + 1
			} else {
				common[i][j] = max(common[i+1][j], common[i][j+1])
			}
		}
	}
	var out []string
	change := func(mark, line string) {
		if text := strings.TrimSpace(line); text != "" && !strings.HasPrefix(text, "#") {
			out = append(out, mark+line)
		}
	}
	i, j := 0, 0
	for i < len(a) || j < len(b) {
		switch {
		case i < len(a) && j < len(b) && a[i] == b[j]:
			i, j = i+1, j+1
		case j == len(b) || (i < len(a) && common[i+1][j] >= common[i][j+1]):
			change("- ", a[i])
			i++
		default:
			change("+ ", b[j])
			j++
		}
	}
	return strings.Join(out, "\n")
}
