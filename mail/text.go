package mail

import (
	"html"
	"regexp"
	"strings"
)

var (
	reTag    = regexp.MustCompile(`(?is)<(/?)([a-z0-9]+)([^>]*)>`)
	reHidden = regexp.MustCompile(`(?is)<(head|style|script|title)[^>]*>.*?</(head|style|script|title)>|<!--.*?-->|<![^>]*>`)
	reHref   = regexp.MustCompile(`(?is)\bhref\s*=\s*("([^"]*)"|'([^']*)')`)
	reSpaces = regexp.MustCompile(`[ \t\r\n\f]+`)
	reBlank  = regexp.MustCompile(`\n[ \t]+|[ \t]+\n`)
	reLines  = regexp.MustCompile(`\n{3,}`)
)

var blocks = map[string]bool{
	"p": true, "div": true, "table": true, "tr": true, "ul": true, "ol": true, "h1": true, "h2": true, "h3": true,
	"h4": true, "h5": true, "h6": true, "blockquote": true, "section": true, "header": true, "footer": true, "hr": true,
}

// HTMLToText makes the plain-text part of an email from its HTML: paragraphs and line breaks kept, links written as
// "text (url)", list items as "- item".
func HTMLToText(s string) string {
	s = reHidden.ReplaceAllString(s, "")
	var out strings.Builder
	var hrefs []string // the open links' targets
	var linkText strings.Builder
	inLink := 0
	last := 0
	text := func(t string) {
		t = reSpaces.ReplaceAllString(html.UnescapeString(t), " ")
		if inLink > 0 {
			linkText.WriteString(t)
		} else {
			out.WriteString(t)
		}
	}
	for _, m := range reTag.FindAllStringSubmatchIndex(s, -1) {
		text(s[last:m[0]])
		last = m[1]
		closing := s[m[2]:m[3]] == "/"
		name := strings.ToLower(s[m[4]:m[5]])
		attrs := s[m[6]:m[7]]
		switch {
		case name == "a" && !closing:
			href := ""
			if h := reHref.FindStringSubmatch(attrs); h != nil {
				href = html.UnescapeString(h[2] + h[3])
			}
			hrefs = append(hrefs, href)
			inLink++
		case name == "a" && closing && inLink > 0:
			inLink--
			href := hrefs[len(hrefs)-1]
			hrefs = hrefs[:len(hrefs)-1]
			label := strings.TrimSpace(linkText.String())
			linkText.Reset()
			switch {
			case href == "" || strings.HasPrefix(href, "#") || href == label:
				out.WriteString(label)
			case label == "":
				out.WriteString(href)
			default:
				out.WriteString(label + " (" + href + ")")
			}
		case name == "br":
			out.WriteString("\n")
		case name == "li" && !closing:
			out.WriteString("\n- ")
		case name == "td" || name == "th":
			if closing {
				out.WriteString(" ")
			}
		case blocks[name]:
			out.WriteString("\n\n")
		}
	}
	text(s[last:])
	r := reBlank.ReplaceAllString(out.String(), "\n")
	r = reBlank.ReplaceAllString(r, "\n")
	r = reLines.ReplaceAllString(r, "\n\n")
	return strings.TrimSpace(r)
}
