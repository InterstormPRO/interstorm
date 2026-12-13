package websearch

// Yandex Search API: the paid index.
//
// It is the provider a Russian deployment actually wants for Russian-language
// queries, and it is the only one of the three that bills per request. That
// combination decides the shape of this file: the request is explicit about the
// index and the page size, because every call costs money, and an empty answer
// is reported as empty rather than retried through another engine unless the
// administrator opted into the fallback.
//
// The API answers with a JSON envelope holding a Base64-encoded XML document —
// the same payload the old Yandex.XML search produced. The XML is walked rather
// than unmarshalled into a fixed struct because the element nesting differs
// between the ru and the international indexes, and a decoder that insists on
// one shape fails on the other.

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"

	websearchdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/websearch"
)

// yandexEndpoint is the synchronous web-search method of the Search API v2.
const yandexEndpoint = "https://searchapi.api.cloud.yandex.net/v2/web/search"

// yandexNoResults is the payload's own "nothing was found" code. It is not an
// error, and confusing the two is exactly how an agent gets told the web is
// empty when the account simply ran out of money.
const yandexNoResults = "15"

// yandexOK is the payload's "the request succeeded" code. Every answer carries an
// <error> element, so a parser that reads any code as a failure reports a
// working search as a broken account — which the administrator then "fixes" by
// replacing a key that was never the problem.
const yandexOK = "0"

type yandexSearch struct {
	t        *transport
	apiKey   string
	folderID string
	// endpoint is the search method to call. buildSearcher passes the production
	// constant and only a fixture overrides it, so the envelope and XML rules can
	// be tested without an account. It is not a setting.
	endpoint string
}

// yandexRequest is the POST body. The API wants its numbers as strings and its
// enums as names, so the fields are typed accordingly rather than as ints.
type yandexRequest struct {
	Query struct {
		SearchType string `json:"searchType"`
		QueryText  string `json:"queryText"`
		FamilyMode string `json:"familyMode"`
		Page       string `json:"page"`
	} `json:"query"`
	GroupSpec struct {
		GroupMode    string `json:"groupMode"`
		GroupsOnPage string `json:"groupsOnPage"`
		DocsInGroup  string `json:"docsInGroup"`
	} `json:"groupSpec"`
	L10n           string `json:"l10n"`
	FolderID       string `json:"folderId,omitempty"`
	ResponseFormat string `json:"responseFormat"`
}

// yandexEnvelope is the JSON answer: the XML, base64-encoded, plus a request id
// worth quoting to a human when the account starts refusing.
type yandexEnvelope struct {
	RawData string `json:"rawData"`
	ID      string `json:"id"`
}

func (y *yandexSearch) Search(ctx context.Context, query string, limit int, settings *websearchdom.Settings) ([]websearchdom.Result, error) {
	// Yandex rejects a query longer than 400 characters, and a model that pasted
	// a paragraph into `query` is a realistic caller. Trimming to the limit is
	// kinder than provoking an API error the administrator will read as a
	// broken key.
	if runes := []rune(query); len(runes) > 400 {
		query = string(runes[:400])
	}

	var req yandexRequest
	searchType, localization := yandexIndexes(settings)
	req.Query.SearchType = searchType
	req.Query.QueryText = query
	req.Query.FamilyMode = "FAMILY_MODE_NONE"
	req.Query.Page = "0"
	req.GroupSpec.GroupMode = "GROUP_MODE_FLAT"
	req.GroupSpec.GroupsOnPage = strconv.Itoa(limit)
	req.GroupSpec.DocsInGroup = "1"
	req.L10n = localization
	req.FolderID = y.folderID
	req.ResponseFormat = "FORMAT_XML"

	body, err := json.Marshal(req)
	if err != nil {
		return nil, fmt.Errorf("websearch: encode the yandex request: %w", err)
	}

	resp, err := y.t.post(ctx, y.endpoint, "application/json", body, map[string]string{
		"Authorization": "Api-Key " + y.apiKey,
	})
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()

	payload, readErr := readBody(resp.Body)
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		// A 401/403 here is the key or the folder, which the settings page has
		// to be able to distinguish from an engine that is down. A 429 is the
		// account's quota, which is a refusal for now, not a broken setup.
		switch resp.StatusCode {
		case http.StatusUnauthorized, http.StatusForbidden:
			return nil, fmt.Errorf("%w: the Yandex Search API refused the key (%s)", websearchdom.ErrBlocked, resp.Status)
		case http.StatusTooManyRequests:
			return nil, fmt.Errorf("%w: the Yandex Search API rate-limited this deployment", websearchdom.ErrBlocked)
		default:
			return nil, classifyStatus(resp)
		}
	}
	if readErr != nil {
		return nil, readErr
	}

	var envelope yandexEnvelope
	if err := json.Unmarshal(payload, &envelope); err != nil {
		return nil, &engineDownError{detail: "the Yandex Search API answered something that is not its JSON envelope"}
	}
	if strings.TrimSpace(envelope.RawData) == "" {
		return nil, &engineDownError{detail: "the Yandex Search API answered with no payload"}
	}
	doc, err := base64.StdEncoding.DecodeString(envelope.RawData)
	if err != nil {
		return nil, &engineDownError{detail: "the Yandex Search API sent payload that is not base64"}
	}

	results, applicationErr, err := parseYandexXML(doc, limit)
	if err != nil {
		return nil, err
	}
	if applicationErr != "" {
		return nil, &engineDownError{detail: "the Yandex Search API reported: " + applicationErr}
	}
	if len(results) == 0 {
		return nil, websearchdom.ErrEmpty
	}
	return results, nil
}

// yandexIndexes maps the administrator's index choice onto the API's search type
// and localisation. The three names on the settings form are the ones Yandex
// sells: the Russian index, the Turkish one, and "world" for everything else.
func yandexIndexes(settings *websearchdom.Settings) (searchType, localization string) {
	index := "ru"
	if settings != nil && strings.TrimSpace(settings.YandexIndex) != "" {
		index = strings.ToLower(strings.TrimSpace(settings.YandexIndex))
	}
	switch index {
	case "tr":
		return "SEARCH_TYPE_TR", "LOCALIZATION_TR"
	case "world", "com", "en":
		return "SEARCH_TYPE_COM", "LOCALIZATION_EN"
	default:
		return "SEARCH_TYPE_RU", "LOCALIZATION_RU"
	}
}

// parseYandexXML walks the payload for <doc> elements at any depth and reads
// their url, title and snippet. A <doc> that carries no address is dropped:
// Yandex nests site-section entries under a parent document, and those have a
// title and a passage but nothing to cite.
func parseYandexXML(doc []byte, limit int) ([]websearchdom.Result, string, error) {
	dec := xml.NewDecoder(bytes.NewReader(doc))
	dec.Strict = false

	var (
		results  []websearchdom.Result
		appErr   string
		sawError bool
	)
	for {
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			// The payload is machine-generated; a token error this far means it
			// is not the document we were promised.
			return nil, "", &engineDownError{detail: "the Yandex Search API payload is not readable XML: " + err.Error()}
		}
		start, ok := tok.(xml.StartElement)
		if !ok {
			continue
		}
		switch start.Name.Local {
		case "error":
			// The status lives in a nested <text> element; bare chardata is what the
			// older payloads use. Reading only one of the two loses the sentence the
			// administrator needs.
			var e struct {
				Code   string `xml:"code,attr"`
				Text   string `xml:"text"`
				Inline string `xml:",chardata"`
			}
			if err := dec.DecodeElement(&e, &start); err == nil && e.Code != yandexNoResults && e.Code != yandexOK {
				sawError = true
				appErr = firstNonEmpty(e.Text, e.Inline, "error code "+e.Code)
				if appErr == "error code "+e.Code && e.Code == "" {
					appErr = "the Yandex Search API reported an error without a code"
				}
			}
		case "doc":
			var d yandexDoc
			if err := dec.DecodeElement(&d, &start); err != nil {
				continue
			}
			if r := d.result(); r.URL != "" {
				results = append(results, r)
			}
		}
		if sawError {
			break
		}
	}
	if sawError {
		return nil, appErr, nil
	}
	return finishResults(results, limit), "", nil
}

// yandexDoc is one search result. title and headline are text blocks that may
// carry markup or <word> children depending on the index, so both are read
// through a node that knows the two shapes.
type yandexDoc struct {
	Title    yandexNode `xml:"title"`
	URL      string     `xml:"url"`
	Headline yandexNode `xml:"headline"`
	Passages yandexNode `xml:"passages"`
}

func (d yandexDoc) result() websearchdom.Result {
	return websearchdom.Result{
		Title:   firstNonEmpty(d.Title.plain(), d.URL),
		URL:     strings.TrimSpace(d.URL),
		Snippet: firstNonEmpty(d.Headline.plain(), d.Passages.plain()),
	}
}

// yandexNode is a text block in either of the two forms the payload uses.
type yandexNode struct {
	Text  string       `xml:",chardata"`
	Words []yandexWord `xml:"word"`
	Raw   string       `xml:",innerxml"`
}

type yandexWord struct {
	Title string `xml:"title,attr"`
	Text  string `xml:",chardata"`
	Raw   string `xml:",innerxml"`
}

// text is the word in its readable form, in the order the payload uses: the
// element's own markup stripped, then bare chardata, then the title attribute.
//
// Chardata alone would be wrong: the engine wraps the matched words in <mark>,
// and text inside a child element is not chardata of this one, so every
// highlighted word would drop out and the snippet would arrive with holes in it.
func (w yandexWord) text() string {
	return cleanHTML(firstNonEmpty(w.Raw, w.Text, w.Title))
}

// plain reads the block's text: chardata first, then the words of its <word>
// children, then its raw markup stripped. The last step also drops the <mark>
// tags Yandex puts around the matched words, which would otherwise arrive as
// literal markup in a tool result.
func (n yandexNode) plain() string {
	if text := cleanHTML(n.Text); text != "" {
		return text
	}
	parts := make([]string, 0, len(n.Words))
	for _, w := range n.Words {
		if word := w.text(); word != "" {
			parts = append(parts, word)
		}
	}
	if len(parts) > 0 {
		return strings.Join(parts, " ")
	}
	return cleanHTML(n.Raw)
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}
