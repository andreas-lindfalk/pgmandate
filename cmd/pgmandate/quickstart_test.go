package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// TestTheQuickstartJobRunsForEveryPackageInTheBinary keeps the path filter of
// the quickstart workflow in step with the binary: a pull request that changes
// any of this module's packages the image is built from builds the image and
// walks deploy/quickstart/smoke.sh, as docs/running.md promises.
func TestTheQuickstartJobRunsForEveryPackageInTheBinary(t *testing.T) {
	out, err := exec.Command("go", "list", "-deps", "-f", "{{.ImportPath}}", ".").Output()
	require.NoError(t, err)
	const module = "github.com/andreas-lindfalk/pgmandate"
	needed := map[string]bool{}
	for _, pkg := range strings.Fields(string(out)) {
		switch {
		case pkg == module:
			needed["*.go"] = true
		case strings.HasPrefix(pkg, module+"/"):
			top, _, _ := strings.Cut(strings.TrimPrefix(pkg, module+"/"), "/")
			needed[top+"/**"] = true
		}
	}
	require.True(t, needed["cmd/**"], "go list names the binary's own package")
	// gen/ is written by make gen from proto/, which the filter names.
	delete(needed, "gen/**")

	workflow, err := os.ReadFile(filepath.Join("..", "..", ".github", "workflows", "quickstart.yml"))
	require.NoError(t, err)
	_, rest, found := strings.Cut(string(workflow), "\n  pull_request:\n    paths:\n")
	require.True(t, found, "the workflow filters pull requests by path")
	filter, _, _ := strings.Cut(rest, "\njobs:")
	var paths []string
	for _, m := range regexp.MustCompile(`(?m)^\s+- "([^"]+)"$`).FindAllStringSubmatch(filter, -1) {
		paths = append(paths, m[1])
	}
	require.NotEmpty(t, paths)

	var missing []string
	for path := range needed {
		if !slices.Contains(paths, path) {
			missing = append(missing, path)
		}
	}
	slices.Sort(missing)
	require.Empty(t, missing, "the quickstart job does not run when these change")
}

// commandLine is one pgmandate command as a document or a script names it:
// its subcommand, such as "agent token", and the flags it is given.
type commandLine struct {
	sub   string
	flags []string
}

var (
	subcommandWord = regexp.MustCompile(`^[a-z][a-z-]*$`)
	flagWord       = regexp.MustCompile(`^-[a-z][a-z-]*$`)
)

// endOfShellCommand is where a command ends in a script: a pipe, the end of a
// substitution, a redirect or the next command.
var endOfShellCommand = regexp.MustCompile(`[|)>;]|&&`)

// commandsIn reads the pgmandate commands that follow one of the given
// prefixes in a text, each to the end of its line or of its code span. A
// line that ends in a backslash goes on in the next one. In a script a
// command also ends where the shell ends it, so the flags of what it is
// piped into are not taken for its own.
func commandsIn(text string, script bool, prefixes ...string) []commandLine {
	text = strings.ReplaceAll(text, "\\\n", " ")
	var found []commandLine
	for _, prefix := range prefixes {
		rest := text
		for {
			_, after, ok := strings.Cut(rest, prefix)
			if !ok {
				break
			}
			rest = after
			line, _, _ := strings.Cut(after, "\n")
			line, _, _ = strings.Cut(line, "`")
			if end := endOfShellCommand.FindStringIndex(line); script && end != nil {
				line = line[:end[0]]
			}
			words := strings.Fields(line)
			var command commandLine
			for len(words) > 0 && len(strings.Fields(command.sub)) < 2 && subcommandWord.MatchString(words[0]) {
				command.sub = strings.TrimSpace(command.sub + " " + words[0])
				words = words[1:]
			}
			if command.sub == "" {
				continue
			}
			for _, word := range words {
				if flagWord.MatchString(word) {
					command.flags = append(command.flags, word)
				}
			}
			found = append(found, command)
		}
	}
	return found
}

// TestTheQuickstartInTheDocsIsTheOneCIWalks keeps the quickstart a reader is
// given, in the README and in docs/quickstart.md, in step with
// deploy/quickstart/smoke.sh, which CI walks on the image: every command the
// two name, with every flag they give it, every address they post to and
// every refund they propose is one the smoke test runs. A step that is
// renamed, or added to a document alone, fails here and not for a reader.
func TestTheQuickstartInTheDocsIsTheOneCIWalks(t *testing.T) {
	root := filepath.Join("..", "..")
	read := func(parts ...string) string {
		data, err := os.ReadFile(filepath.Join(append([]string{root}, parts...)...))
		require.NoError(t, err)
		return string(data)
	}
	smoke := read("deploy", "quickstart", "smoke.sh")
	// Each time the smoke test runs a subcommand, with the flags of that time.
	walked := map[string][][]string{}
	for _, command := range commandsIn(smoke, true, "pgm ", "/pgmandate ") {
		walked[command.sub] = append(walked[command.sub], command.flags)
	}
	require.Contains(t, walked, "apply", "the smoke test's commands were read")
	require.NotContains(t, walked["agent token"][0], "-n", "a flag of what a command is piped into is not its own")

	readme := read("README.md")
	_, try, found := strings.Cut(readme, "\n## Try it\n")
	require.True(t, found, "the README has its quickstart under Try it")
	try, _, _ = strings.Cut(try, "\n## ")
	documents := map[string]string{"README.md": try, "docs/quickstart.md": read("docs", "quickstart.md")}

	post := regexp.MustCompile(`/mandate\.[a-z0-9.]+Service/[A-Za-z]+`)
	refund := regexp.MustCompile(`\{"order_id":"([A-Z0-9-]+)","amount_paid":([0-9]+)\}`)
	for name, text := range documents {
		commands := commandsIn(text, false, "pgm ")
		require.NotEmpty(t, commands, "%s names no commands", name)
		for _, command := range commands {
			require.Contains(t, walked, command.sub, "%s names `pgm %s`, which the smoke test never runs", name, command.sub)
			// One run of it in the smoke test has every flag the document gives it.
			together := slices.ContainsFunc(walked[command.sub], func(ran []string) bool {
				return !slices.ContainsFunc(command.flags, func(flag string) bool { return !slices.Contains(ran, flag) })
			})
			require.True(t, together, "%s gives `pgm %s` the flags %v, which the smoke test never gives it together: it runs it with %v", name, command.sub, command.flags, walked[command.sub])
		}
		for _, path := range post.FindAllString(text, -1) {
			require.Contains(t, smoke, path, "%s posts to %s, which the smoke test never does", name, path)
		}
		for _, m := range refund.FindAllStringSubmatch(text, -1) {
			require.Contains(t, smoke, "refund "+m[1]+" "+m[2]+" ", "%s proposes a refund of %s for %s, which the smoke test never does", name, m[2], m[1])
		}
	}
	// Both walk every step: the README in short, the document in full.
	for _, sub := range []string{"apply", "receiver", "agent token", "propose", "plan"} {
		for name, text := range documents {
			require.Contains(t, text, "pgm "+sub, "%s has no step for `pgm %s`", name, sub)
		}
	}
	require.Len(t, refund.FindAllString(documents["docs/quickstart.md"], -1), 4, "docs/quickstart.md proposes the four refunds")
	// One receiver for both actions, as the document's facts step says.
	require.Contains(t, documents["docs/quickstart.md"], "with both actions' audiences, separated by a comma")
	require.Contains(t, smoke, `receiver -tenant "$tenant" -audience "$audience,$refund_audience"`, "the smoke test starts one receiver with both audiences")

	// The pictures and pages the README shows are in the repository.
	local := regexp.MustCompile(`\]\(([^)#:]+)(#[^)]*)?\)`)
	for _, m := range local.FindAllStringSubmatch(readme, -1) {
		_, err := os.Stat(filepath.Join(root, filepath.FromSlash(m[1])))
		require.NoError(t, err, "the README links to %s", m[1])
	}
}
