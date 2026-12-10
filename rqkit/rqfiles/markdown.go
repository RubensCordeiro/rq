package rqfiles

import (
	"regexp"
	"slices"
	"strings"

	"github.com/RubensCordeiro/rq/rqkit"
)

var (
	atxHeading = regexp.MustCompile(`^ {0,3}(#{1,6})(?:[ \t]+(.*?))??(?:[ \t]+#+)?[ \t]*$`)
	openFence  = regexp.MustCompile("^( {0,3})(`{3,}[^`]*$|~{3,}.*$)")
)

type Doc struct {
	t        *rqkit.T
	file     string
	lines    []string
	headings []mdHeading
	blocks   []codeBlock
}

type mdHeading struct {
	line  int
	level int
	text  string
}

type codeBlock struct {
	line int
	text string
}

type Section struct {
	Heading    string
	Text       string
	CodeBlocks []string
}

func Markdown(t *rqkit.T, path string) *Doc {
	text := strings.TrimPrefix(string(Read(t, path)), "\xef\xbb\xbf")
	text = strings.ReplaceAll(text, "\r\n", "\n")
	d := parse(strings.Split(strings.TrimSuffix(text, "\n"), "\n"))
	d.t, d.file = t, path
	return d
}

func parse(lines []string) *Doc {
	d := &Doc{lines: lines}
	for i := 0; i < len(lines); i++ {
		if m := openFence.FindStringSubmatch(lines[i]); m != nil {
			start := i
			var body []string
			for i++; i < len(lines) && !closes(lines[i], m[2]); i++ {
				body = append(body, dedent(lines[i], len(m[1])))
			}
			d.blocks = append(d.blocks, codeBlock{line: start, text: strings.Join(body, "\n")})
			continue
		}
		if m := atxHeading.FindStringSubmatch(lines[i]); m != nil {
			d.headings = append(d.headings, mdHeading{line: i, level: len(m[1]), text: m[2]})
		}
	}
	return d
}

func closes(line, opening string) bool {
	marker := opening[:len(opening)-len(strings.TrimLeft(opening, opening[:1]))]
	rest := strings.TrimLeft(line, " ")
	if len(line)-len(rest) > 3 {
		return false
	}
	rest = strings.TrimRight(rest, " \t")
	return strings.HasPrefix(rest, marker) && strings.Trim(rest, marker[:1]) == ""
}

func dedent(line string, indent int) string {
	for ; indent > 0 && strings.HasPrefix(line, " "); indent-- {
		line = line[1:]
	}
	return line
}

func (d *Doc) Has(heading string) bool {
	return d.find(heading) >= 0
}

func (d *Doc) find(heading string) int {
	return slices.IndexFunc(d.headings, func(h mdHeading) bool { return h.text == heading })
}

func (d *Doc) Section(heading string) Section {
	at := d.find(heading)
	if at < 0 {
		d.t.Fail(rqkit.MsgFilesSectionMissing, rqkit.P{"file": short(d.file), "section": short(heading)})
	}
	found := d.headings[at]
	start, end := found.line+1, len(d.lines)
	for _, h := range d.headings[at+1:] {
		if h.level <= found.level {
			end = h.line
			break
		}
	}
	s := Section{Heading: heading, Text: strings.Trim(strings.Join(d.lines[start:end], "\n"), "\n")}
	for _, b := range d.blocks {
		if b.line >= start && b.line < end {
			s.CodeBlocks = append(s.CodeBlocks, b.text)
		}
	}
	return s
}
