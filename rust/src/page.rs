use std::cell::Cell;

use html5ever::TokenizerResult;
use html5ever::buffer_queue::BufferQueue;
use html5ever::tendril::StrTendril;
use html5ever::tokenizer::{
    StartTag, TagToken, Token, TokenSink, TokenSinkResult, Tokenizer, TokenizerOpts,
};
use html5ever::tree_builder::{Tracer, TreeBuilder, TreeBuilderOpts, TreeSink};
use reqwest::Url;
use scraper::node::Element;
use scraper::{ElementRef, Html, HtmlTreeSink, Node};

use crate::rules::{
    CharacterCodeUnits, InputLists, OtherTypes, PageInputs, ResolveAgainst, ScriptUrl, Take,
};

type Handle = <HtmlTreeSink as TreeSink>::Handle;

const MOST_ELEMENTS_HELD: usize = 512;
const MOST_NODES_THE_PAGE_DOES_NOT_NAME: usize = 100_000;

pub(crate) struct Page<'a> {
    url: &'a str,
    html: Html,
}

impl<'a> Page<'a> {
    pub(crate) fn new(url: &'a str, page: &str) -> Self {
        Self {
            url,
            html: parse_page(page),
        }
    }

    fn elements(&self, name: &str) -> impl Iterator<Item = ElementRef<'_>> {
        self.html
            .tree
            .root()
            .descendants()
            .filter_map(ElementRef::wrap)
            .filter(move |element| element.value().name() == name)
            .filter(move |element| {
                name != "input"
                    || !element.ancestors().any(|ancestor| match ancestor.value() {
                        Node::Element(element) => {
                            matches!(element.name(), "template" | "noscript")
                        }
                        _ => false,
                    })
            })
    }

    pub(crate) fn script_url(&self, rule: &ScriptUrl) -> Option<String> {
        let scripts = self.elements("script");
        let found = match rule {
            ScriptUrl::FirstOf { alternatives } => {
                return alternatives.iter().find_map(|rule| self.script_url(rule));
            }
            ScriptUrl::ScriptSrc {
                r#type,
                src_matches,
                take: Take::Last,
                resolve_against: ResolveAgainst::PageUrl,
            } => scripts
                .filter(|script| script.attr("type") == Some(r#type))
                .filter_map(|script| script.attr("src"))
                .filter(|src| src_matches.is_match(src))
                .last()
                .map(str::to_owned),
            ScriptUrl::ScriptTextBetween {
                before,
                after,
                value_matches,
                take: Take::Last,
                resolve_against: ResolveAgainst::PageUrl,
            } => scripts
                .filter(|script| script.attr("src").is_none())
                .flat_map(|script| texts_between(&script.text().collect::<String>(), before, after))
                .filter(|text| value_matches.is_match(text))
                .last(),
            ScriptUrl::ScriptSrcWithoutType {
                src_matches,
                src_length,
                take: Take::Last,
                resolve_against: ResolveAgainst::PageUrl,
            } => scripts
                .filter(|script| script.attr("type").is_none())
                .filter_map(|script| script.attr("src"))
                .filter(|src| src.chars().count() == *src_length && src_matches.is_match(src))
                .last()
                .map(str::to_owned),
        };
        let page_url = Url::parse(self.url).ok()?;
        Some(page_url.join(&found?).ok()?.into())
    }

    pub(crate) fn input_lists(&self, rule: &PageInputs) -> (String, String) {
        let PageInputs::PageInputs(rule) = rule;
        let now: String = self
            .elements("input")
            .filter_map(|input| entry(input.value(), rule))
            .collect();
        let added: String = rule
            .later_additions
            .iter()
            .filter(|addition| addition.page_url == self.url)
            .map(|addition| addition.prepend.as_str())
            .collect();
        let later = added + &now;
        (now, later)
    }
}

fn texts_between(text: &str, before: &str, after: &str) -> Vec<String> {
    let mut found = Vec::new();
    let mut rest = text;
    while let Some((_, starts_here)) = rest.split_once(before) {
        let Some(length) = starts_here.find(after) else {
            break;
        };
        found.push(starts_here[..length].to_owned());
        rest = &starts_here[length..];
    }
    found
}

fn parse_page(page: &str) -> Html {
    let builder = TreeBuilder::new(
        HtmlTreeSink::new(Html::new_document()),
        TreeBuilderOpts::default(),
    );
    let tokenizer = Tokenizer::new(BoundedNesting::new(builder), TokenizerOpts::default());
    let input = BufferQueue::default();
    input.push_back(StrTendril::from_slice(page));
    loop {
        match tokenizer.feed(&input) {
            TokenizerResult::Done => break,
            TokenizerResult::Script(_) | TokenizerResult::EncodingIndicator(_) => {}
        }
    }
    tokenizer.end();
    tokenizer.sink.parser.sink.finish()
}

struct BoundedNesting {
    parser: TreeBuilder<Handle, HtmlTreeSink>,
    tokens: Cell<usize>,
    is_full: Cell<bool>,
}

impl BoundedNesting {
    fn new(parser: TreeBuilder<Handle, HtmlTreeSink>) -> Self {
        Self {
            parser,
            tokens: Cell::new(0),
            is_full: Cell::new(false),
        }
    }

    fn parse(&self, token: Token, line_number: u64) -> TokenSinkResult<Handle> {
        let result = self.parser.process_token(token, line_number);
        let held = HeldByTheParser::default();
        self.parser.trace_handles(&held);
        let nodes = self.parser.sink.0.borrow().tree.values().len();
        self.is_full.set(
            held.0.get() >= MOST_ELEMENTS_HELD
                || nodes >= self.tokens.get() + MOST_NODES_THE_PAGE_DOES_NOT_NAME,
        );
        result
    }
}

impl TokenSink for BoundedNesting {
    type Handle = Handle;

    fn process_token(&self, token: Token, line_number: u64) -> TokenSinkResult<Handle> {
        self.tokens.set(self.tokens.get() + 1);
        let token = match token {
            TagToken(mut tag) if tag.kind == StartTag && self.is_full.get() => {
                if self.adjusted_current_node_present_but_not_in_html_namespace() {
                    tag.self_closing = true;
                } else if !holds_no_elements(&tag.name) {
                    return TokenSinkResult::Continue;
                }
                TagToken(tag)
            }
            other => other,
        };
        self.parse(token, line_number)
    }

    fn end(&self) {
        self.parser.end();
    }

    fn adjusted_current_node_present_but_not_in_html_namespace(&self) -> bool {
        self.parser
            .adjusted_current_node_present_but_not_in_html_namespace()
    }
}

#[derive(Default)]
struct HeldByTheParser(Cell<usize>);

impl Tracer for HeldByTheParser {
    type Handle = Handle;

    fn trace_handle(&self, _: &Handle) {
        self.0.set(self.0.get() + 1);
    }
}

fn holds_no_elements(name: &str) -> bool {
    matches!(
        name,
        "iframe"
            | "input"
            | "noembed"
            | "noframes"
            | "noscript"
            | "plaintext"
            | "script"
            | "style"
            | "textarea"
            | "title"
            | "xmp"
    )
}

fn entry(input: &Element, rule: &InputLists) -> Option<String> {
    let kind = match (input.attr("type"), &rule.other_types) {
        (None, _) => rule.missing_type,
        (Some(kind), _) if rule.omit_types.iter().any(|omitted| omitted == kind) => return None,
        (Some(kind), OtherTypes::Omit) => *rule.type_values.get(kind)?,
    };
    let autocomplete = match input.attr("autocomplete") {
        None => rule.missing_autocomplete,
        Some(value) => *rule
            .autocomplete_values
            .get(value)
            .unwrap_or(&rule.other_autocomplete),
    };
    let required = match input.attr("required") {
        Some(_) => rule.required_present,
        None => rule.required_absent,
    };
    let default = match input.attr("value") {
        None | Some("") => rule.default_absent,
        Some(_) => rule.default_present,
    };
    let sum_of = |name, missing| match (input.attr(name), &rule.character_code_units) {
        (None, _) => missing,
        (Some(text), CharacterCodeUnits::Utf16) => text.encode_utf16().map(i64::from).sum(),
    };
    let numbers = [
        kind,
        autocomplete,
        rule.typed,
        required,
        sum_of("id", rule.missing_id),
        sum_of("name", rule.missing_name),
        default,
    ];
    let numbers = numbers.map(|number| number.to_string());
    Some(numbers.join(&rule.number_separator) + &rule.entry_terminator)
}
