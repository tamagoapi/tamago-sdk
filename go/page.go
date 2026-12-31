package tamagoapi

import (
	"iter"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf16"

	"golang.org/x/net/html"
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
	tokens := html.NewTokenizer(strings.NewReader(page))
	for tokens.Next() != html.ErrorToken {
		raw := tokens.Raw()
		if name, _ := tokens.TagName(); slices.Contains(formatting, string(name)) {
			raw = []byte(" ")
		}
		kept.Write(raw)
	}
	return startOfAFormattingTag.ReplaceAllString(kept.String(), "< $1")
}

func (r *sensorRules) scriptURL(page *html.Node, pageURL string) (string, bool) {
	var last string
	for script := range elementsNamed("script", page) {
		kind, hasKind := attribute(script, "type")
		source, hasSource := attribute(script, "src")
		if hasKind && kind == r.ScriptURL.Type && hasSource && r.ScriptURL.SrcMatches.MatchString(source) {
			last = source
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
