// Command readmerelease catches README.md up with the newest CHANGELOG.md
// release (#356): it adds the "vX.Y.Z (" entry to the Release notes
// section and moves the end of the `Protocol` range line to that version,
// which is what scripts/check-readme-releases.sh checks (#341).
//
// usage: go run ./scripts/readmerelease [CHANGELOG [README]]
//
// It only edits the README when something is missing, so a second run
// changes nothing. See docs/notes/356-readme-release-pr.md.
package main

import (
	"errors"
	"fmt"
	"os"
	"regexp"
	"strings"
)

func main() {
	changelog, readme := "CHANGELOG.md", "README.md"
	if len(os.Args) > 1 {
		changelog = os.Args[1]
	}
	if len(os.Args) > 2 {
		readme = os.Args[2]
	}
	if err := run(changelog, readme); err != nil {
		fmt.Fprintln(os.Stderr, "readmerelease:", err)
		os.Exit(1)
	}
}

func run(changelogPath, readmePath string) error {
	cl, err := os.ReadFile(changelogPath)
	if err != nil {
		return err
	}
	rd, err := os.ReadFile(readmePath)
	if err != nil {
		return err
	}
	out, err := update(string(cl), string(rd))
	if err != nil {
		return err
	}
	if out == string(rd) {
		fmt.Println("README release notes are up to date")
		return nil
	}
	fmt.Println("README release notes updated")
	return os.WriteFile(readmePath, []byte(out), 0o644)
}

type release struct {
	version string // 0.29.9
	date    string // 2026-12-04
	items   []item
}

type item struct {
	section string // changelog heading: Documentation, Bug fixes, ...
	scope   string // may be empty
	text    string
	refs    []string // issue and PR numbers, without the sha link
}

var (
	headingRe = regexp.MustCompile(`^## \[(\d+\.\d+\.\d+)\].*\((\d{4}-\d{2}-\d{2})\)\s*$`)
	refRe     = regexp.MustCompile(`\[#(\d+)\]\(`)
	scopeRe   = regexp.MustCompile(`^\*\*([^*]+):\*\* `)
	// protocolRe matches the line the check script reads. It only
	// matches while Protocol is the same in every release: a bump needs
	// words only a person can write.
	protocolRe = regexp.MustCompile("(?m)^`Protocol` is (\\d+) in every release to date \\(v0\\.1\\.0 to v(\\d+\\.\\d+\\.\\d+)\\)")
)

// newest reads the first release section of a release-please CHANGELOG.
func newest(changelog string) (release, error) {
	var rel release
	section := ""
	found := false
	for line := range strings.SplitSeq(changelog, "\n") {
		if m := headingRe.FindStringSubmatch(line); m != nil {
			if found {
				break
			}
			found = true
			rel.version, rel.date = m[1], m[2]
			continue
		}
		if !found {
			continue
		}
		if strings.HasPrefix(line, "## ") {
			break
		}
		if s, ok := strings.CutPrefix(line, "### "); ok {
			section = strings.TrimSpace(s)
			continue
		}
		if s, ok := strings.CutPrefix(line, "* "); ok {
			rel.items = append(rel.items, parseItem(section, s))
		}
	}
	if !found {
		return rel, errors.New("no '## [x.y.z] (date)' heading in the changelog")
	}
	return rel, nil
}

func parseItem(section, s string) item {
	it := item{section: section}
	for _, m := range refRe.FindAllStringSubmatch(s, -1) {
		it.refs = append(it.refs, m[1])
	}
	if m := scopeRe.FindStringSubmatch(s); m != nil {
		it.scope = m[1]
		s = s[len(m[0]):]
	}
	// The text ends at the first link group: " ([#12](...)) ([sha](...))".
	if i := strings.Index(s, " ([`"); i >= 0 {
		s = s[:i]
	} else if i := strings.Index(s, " (["); i >= 0 {
		s = s[:i]
	}
	it.text = strings.TrimSpace(s)
	return it
}

func update(changelog, readme string) (string, error) {
	rel, err := newest(changelog)
	if err != nil {
		return "", err
	}

	m := protocolRe.FindStringSubmatchIndex(readme)
	if m == nil {
		return "", errors.New("README has no '`Protocol` is N in every release to date (v0.1.0 to vX.Y.Z)' line; edit it by hand")
	}
	proto := readme[m[2]:m[3]]
	// Move the end of the range; m[4]:m[5] is the old version.
	if readme[m[4]:m[5]] != rel.version {
		readme = readme[:m[4]] + rel.version + readme[m[5]:]
	}

	if !hasEntry(readme, rel.version) {
		const head = "\n## Release notes\n\n"
		i := strings.Index(readme, head)
		if i < 0 {
			return "", errors.New("README has no '## Release notes' section")
		}
		i += len(head)
		readme = readme[:i] + rel.entry(proto) + "\n" + readme[i:]
	}
	return readme, nil
}

func hasEntry(readme, version string) bool {
	return strings.Contains(readme, "\nv"+version+" (")
}

// entry renders one release in the style of the existing notes: a
// header line with the date, then one bullet per changelog item.
func (r release) entry(proto string) string {
	docsOnly := len(r.items) > 0
	for _, it := range r.items {
		if it.section != "Documentation" {
			docsOnly = false
		}
	}
	var b strings.Builder
	b.WriteString("v" + r.version + " (" + r.date + "): ")
	if docsOnly {
		b.WriteString("docs only. ")
	}
	b.WriteString("`Protocol` stays " + proto + ".\n")
	if len(r.items) > 0 {
		b.WriteString("\n")
	}
	for _, it := range r.items {
		b.WriteString(wrap("- "+it.bullet(), "  "))
	}
	return b.String()
}

func (it item) bullet() string {
	s := it.text
	switch {
	case it.section == "Documentation":
		s = "Docs: " + s
	case strings.Contains(strings.ToUpper(it.section), "BREAKING"):
		s = "Breaking: " + s
	case it.scope != "":
		s = it.scope + ": " + s
	}
	if len(it.refs) > 0 {
		s += " (#" + strings.Join(it.refs, ", #") + ")"
	}
	return s + "."
}

// wrap breaks s at 72 columns like the rest of the README, with indent
// on the continuation lines. The result ends in a newline.
func wrap(s, indent string) string {
	var b strings.Builder
	col := 0
	for i, w := range strings.Fields(s) {
		switch {
		case i == 0:
		case col+1+len(w) > 72:
			b.WriteString("\n" + indent)
			col = len(indent)
		default:
			b.WriteString(" ")
			col++
		}
		b.WriteString(w)
		col += len(w)
	}
	b.WriteString("\n")
	return b.String()
}
