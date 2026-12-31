package tamagoapi

import (
	"iter"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf16"
	"unicode/utf8"

	"golang.org/x/net/html"
)

const (
	mostFormattingInAttributes  = 20
	endsAPictureAndHoldsNothing = "<meta>"
)

var (
	formatting            = strings.Fields("a b big code em font i nobr s small strike strong tt u")
	startOfAFormattingTag = regexp.MustCompile(`(?i)<((?:` + strings.Join(formatting, "|") + `)[\s/>])`)
)

func parsePage(page string) (*html.Node, error) {
	return html.Parse(strings.NewReader(withoutFormatting(page)))
}

func withoutFormatting(page string) string {
	var kept strings.Builder
	inAttributes := 0
	tokens := html.NewTokenizer(strings.NewReader(page))
	for kind := tokens.Next(); kind != html.ErrorToken; kind = tokens.Next() {
		raw := tokens.Raw()
		tagName, _ := tokens.TagName()
		name := string(tagName)
		if slices.Contains(formatting, name) {
			if kind == html.EndTagToken || name == "a" || name == "font" {
				kept.WriteByte(' ')
			} else {
				kept.WriteString(endsAPictureAndHoldsNothing)
			}
			continue
		}
		if name == "input" || name == "script" {
			inAttributes += len(startOfAFormattingTag.FindAllIndex(raw, -1))
			if inAttributes <= mostFormattingInAttributes {
				kept.Write(raw)
				continue
			}
		}
		kept.Write(startOfAFormattingTag.ReplaceAll(raw, []byte("< $1")))
	}
	return kept.String()
}

func (r *scriptURLRule) address(page *html.Node, pageURL string) (string, bool) {
	if r.Find == "first_of" {
		for _, alternative := range r.Alternatives {
			if address, found := alternative.address(page, pageURL); found {
				return address, true
			}
		}
		return "", false
	}
	var last string
	for script := range elementsNamed("script", page) {
		if found := r.lastIn(script); found != "" {
			last = found
		}
	}
	base, err := url.Parse(pageURL)
	if last == "" || err != nil || base.Host == "" || base.Scheme != "http" && base.Scheme != "https" {
		return "", false
	}
	address, err := base.Parse(strings.TrimSpace(last))
	if err != nil {
		return "", false
	}
	return address.String(), true
}

func (r *scriptURLRule) lastIn(script *html.Node) string {
	kind, hasKind := attribute(script, "type")
	source, hasSource := attribute(script, "src")
	switch {
	case r.Find == "script_text_between" && !hasSource && script.FirstChild != nil:
		return r.lastBetween(script.FirstChild.Data)
	case r.Find == "script_src" && hasKind && kind == r.Type && hasSource && r.SrcMatches.MatchString(source):
		return source
	case r.Find == "script_src_without_type" && !hasKind && utf8.RuneCountInString(source) == r.SrcLength && r.SrcMatches.MatchString(source):
		return source
	}
	return ""
}

func (r *scriptURLRule) lastBetween(text string) string {
	var last string
	for {
		_, startsHere, found := strings.Cut(text, r.Before)
		length := strings.Index(startsHere, r.After)
		if !found || length < 0 {
			return last
		}
		if between := startsHere[:length]; r.ValueMatches.MatchString(between) {
			last = between
		}
		text = startsHere[length:]
	}
}

func (r *pageInputsRule) lists(page *html.Node, pageURL string) (now, later string) {
	var entries, added strings.Builder
	for input := range elementsNamed("input", page) {
		if leftOut(input) {
			continue
		}
		if numbers := r.entry(input); numbers != nil {
			entries.WriteString(strings.Join(numbers, r.NumberSeparator) + r.EntryTerminator)
		}
	}
	for _, addition := range r.LaterAdditions {
		if addition.PageURL == pageURL {
			added.WriteString(addition.Prepend)
		}
	}
	return entries.String(), added.String() + entries.String()
}

func (r *pageInputsRule) entry(input *html.Node) []string {
	kind, hasKind := attribute(input, "type")
	kindNumber, known := r.TypeValues[kind]
	switch {
	case !hasKind:
		kindNumber = r.MissingType
	case slices.Contains(r.OmitTypes, kind) || !known:
		return nil
	}
	autocomplete, hasAutocomplete := attribute(input, "autocomplete")
	autocompleteNumber, known := r.AutocompleteValues[autocomplete]
	switch {
	case !hasAutocomplete:
		autocompleteNumber = r.MissingAutocomplete
	case !known:
		autocompleteNumber = r.OtherAutocomplete
	}
	requiredNumber := r.RequiredAbsent
	if _, required := attribute(input, "required"); required {
		requiredNumber = r.RequiredPresent
	}
	defaultNumber := r.DefaultAbsent
	if value, _ := attribute(input, "value"); value != "" {
		defaultNumber = r.DefaultPresent
	}
	return []string{
		string(kindNumber),
		string(autocompleteNumber),
		string(r.Typed),
		string(requiredNumber),
		sumOfCodeUnits(input, "id", r.MissingID),
		sumOfCodeUnits(input, "name", r.MissingName),
		string(defaultNumber),
	}
}

func sumOfCodeUnits(input *html.Node, name string, missing number) string {
	text, has := attribute(input, name)
	if !has {
		return string(missing)
	}
	sum := 0
	for _, unit := range utf16.Encode([]rune(text)) {
		sum += int(unit)
	}
	return strconv.Itoa(sum)
}

func elementsNamed(name string, page *html.Node) iter.Seq[*html.Node] {
	return func(yield func(*html.Node) bool) {
		for node := range page.Descendants() {
			if node.Type == html.ElementNode && node.Data == name && !yield(node) {
				return
			}
		}
	}
}

func leftOut(node *html.Node) bool {
	for parent := node.Parent; parent != nil; parent = parent.Parent {
		if parent.Type == html.ElementNode && (parent.Data == "template" || parent.Data == "noscript") {
			return true
		}
	}
	return false
}

func attribute(node *html.Node, name string) (string, bool) {
	for _, attribute := range node.Attr {
		if attribute.Key == name {
			return attribute.Val, true
		}
	}
	return "", false
}
