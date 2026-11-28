package api

import (
	"encoding/json"
	"fmt"
	"net/url"
	"strings"
	"time"
)

// SHABSearchOptions are the filters of a SHAB publication search.
//
// SubRubrics replace Rubrics in the request: the SHAB API ignores subRubrics
// when rubrics is sent as well. LegalForms is filtered on the client side,
// because the API has no legal-form filter; it needs the publication content.
type SHABSearchOptions struct {
	Keyword    string
	Rubrics    []string
	SubRubrics []string // e.g. HR01 (Neueintragung), HR02 (Mutation), HR03 (Löschung)
	Since      string   // YYYY-MM-DD, inclusive
	Until      string   // YYYY-MM-DD, inclusive
	LegalForms []string // eCH-0097 codes, e.g. 0110 (Stiftung)
	Content    bool     // include the publication content in the result
	Page       int      // 0-based; with LegalForms: page of the filtered result
	Size       int
	MaxScan    int // with LegalForms: raw pages of shabScanPageSize scanned at most (default shabDefaultMaxScan)
}

const (
	shabScanPageSize   = 200
	shabDefaultMaxScan = 25
)

// Filtered reports whether options beyond keyword/rubric/paging are set.
func (o SHABSearchOptions) Filtered() bool {
	return len(o.SubRubrics) > 0 || o.Since != "" || o.Until != "" || len(o.LegalForms) > 0
}

var shabSubRubricAliases = map[string]string{
	"hr01": "HR01", "new": "HR01", "neu": "HR01", "neueintragung": "HR01", "creation": "HR01", "registration": "HR01",
	"hr02": "HR02", "mutation": "HR02", "change": "HR02", "update": "HR02",
	"hr03": "HR03", "deletion": "HR03", "loeschung": "HR03", "löschung": "HR03", "radiation": "HR03",
}

// ParseSHABSubRubrics turns a comma-separated list of subrubric codes or
// aliases (new, mutation, deletion; neueintragung, löschung) into codes.
func ParseSHABSubRubrics(raw string) ([]string, error) {
	return parseCodeList(raw, func(s string) (string, bool) {
		if code, ok := shabSubRubricAliases[strings.ToLower(s)]; ok {
			return code, true
		}
		return "", false
	}, "subrubric (HR01/new, HR02/mutation, HR03/deletion)")
}

var shabLegalFormAliases = map[string]string{
	"ag": "0106", "aktiengesellschaft": "0106",
	"gmbh":           "0107",
	"genossenschaft": "0108", "cooperative": "0108",
	"verein": "0109", "association": "0109",
	"stiftung": "0110", "foundation": "0110", "fondation": "0110", "fondazione": "0110",
}

// ParseSHABLegalForms turns a comma-separated list of legal forms (stiftung,
// verein, ag, gmbh, genossenschaft, or 4-digit eCH-0097 codes) into codes.
func ParseSHABLegalForms(raw string) ([]string, error) {
	return parseCodeList(raw, func(s string) (string, bool) {
		if code, ok := shabLegalFormAliases[strings.ToLower(s)]; ok {
			return code, true
		}
		if len(s) == 4 && strings.Trim(s, "0123456789") == "" {
			return s, true
		}
		return "", false
	}, "legal form (stiftung, verein, ag, gmbh, genossenschaft or a 4-digit code such as 0110)")
}

func parseCodeList(raw string, lookup func(string) (string, bool), what string) ([]string, error) {
	var out []string
	seen := map[string]bool{}
	for _, part := range strings.Split(raw, ",") {
		s := strings.TrimSpace(part)
		if s == "" {
			continue
		}
		code, ok := lookup(s)
		if !ok {
			return nil, fmt.Errorf("unknown %s: %q", what, s)
		}
		if !seen[code] {
			seen[code] = true
			out = append(out, code)
		}
	}
	return out, nil
}

// ValidateSHABDay checks a YYYY-MM-DD day (a real calendar day).
func ValidateSHABDay(day string) error {
	t, err := time.Parse("2006-01-02", day)
	if err != nil || t.Format("2006-01-02") != day {
		return fmt.Errorf("invalid date %q, expected YYYY-MM-DD", day)
	}
	return nil
}

// shabSearchParams builds the query of one raw search request.
func shabSearchParams(o SHABSearchOptions, page, size int, content bool) url.Values {
	params := url.Values{}
	if o.Keyword != "" {
		params.Set("keyword", o.Keyword)
	}
	if len(o.SubRubrics) > 0 {
		params.Set("subRubrics", strings.Join(o.SubRubrics, ","))
	} else if len(o.Rubrics) > 0 {
		params.Set("rubrics", strings.Join(o.Rubrics, ","))
	}
	if o.Since != "" {
		params.Set("publicationDate.start", o.Since)
	}
	if o.Until != "" {
		params.Set("publicationDate.end", o.Until)
	}
	params.Set("publicationStates", "PUBLISHED,CANCELLED")
	params.Set("pageRequest.page", fmt.Sprintf("%d", page))
	params.Set("pageRequest.size", fmt.Sprintf("%d", size))
	params.Set("includeContent", fmt.Sprintf("%t", content))
	params.Set("allowRubricSelection", "false")
	return params
}

// SHABSearchFiltered searches with the extended filters. Without LegalForms it
// is one server-side request (plus the singular/plural variant of a keyword,
// as in SHABSearch). With LegalForms it scans raw pages of 200 with content,
// keeps the matching publications and returns page o.Page of size o.Size of
// the filtered list; Total counts the matches seen, Scanned the raw
// publications read, and Truncated is set when raw results were left unread.
func (c *Client) SHABSearchFiltered(o SHABSearchOptions) (*SHABSearchResult, error) {
	if o.Size <= 0 {
		o.Size = 10
	}
	if len(o.LegalForms) == 0 {
		return c.shabSearchMerged(o)
	}
	maxScan := o.MaxScan
	if maxScan <= 0 {
		maxScan = shabDefaultMaxScan
	}
	skip := o.Page * o.Size
	matched := 0
	out := &SHABSearchResult{Content: []SHABPublication{}, PageRequest: SHABPageRequest{Page: o.Page, Size: o.Size}}
	for raw := 0; raw < maxScan; raw++ {
		res, err := c.shabSearchRawOpts(o, raw, shabScanPageSize, true)
		if err != nil {
			return nil, err
		}
		for _, pub := range res.Content {
			if !pub.HasLegalForm(o.LegalForms) {
				continue
			}
			matched++
			if matched > skip && len(out.Content) < o.Size {
				out.Content = append(out.Content, pub)
			}
		}
		out.Scanned += len(res.Content)
		rawDone := len(res.Content) < shabScanPageSize || out.Scanned >= res.Total
		if rawDone {
			out.Total = matched
			return out, nil
		}
		if len(out.Content) >= o.Size {
			break
		}
	}
	out.Total = matched
	out.Truncated = true
	return out, nil
}

// shabSearchMerged is one server-side page, merged with the singular/plural
// variant of the keyword (deduplicated), like SHABSearch.
func (c *Client) shabSearchMerged(o SHABSearchOptions) (*SHABSearchResult, error) {
	result, err := c.shabSearchRawOpts(o, o.Page, o.Size, o.Content)
	if err != nil {
		return nil, err
	}
	alt := shabPluralVariant(o.Keyword)
	if alt == "" || alt == o.Keyword {
		return result, nil
	}
	v := o
	v.Keyword = alt
	altResult, altErr := c.shabSearchRawOpts(v, o.Page, o.Size, o.Content)
	if altErr != nil {
		return result, nil // ignore variant errors; primary result is good
	}
	seen := make(map[string]bool, len(result.Content))
	for _, pub := range result.Content {
		seen[pub.Meta.ID] = true
	}
	for _, pub := range altResult.Content {
		if !seen[pub.Meta.ID] {
			seen[pub.Meta.ID] = true
			result.Content = append(result.Content, pub)
			result.Total++
		}
	}
	return result, nil
}

func (c *Client) shabSearchRawOpts(o SHABSearchOptions, page, size int, content bool) (*SHABSearchResult, error) {
	u := shabBaseURL + "publications?" + shabSearchParams(o, page, size, content).Encode()
	var result SHABSearchResult
	if err := c.DoGetWithHeaders(u, shabHeaders(), &result, shabCacheTTL); err != nil {
		return nil, fmt.Errorf("SHAB search: %w", err)
	}
	return &result, nil
}

// HasLegalForm reports whether the publication's company (new state, or the
// current state for deletions) has one of the given legal-form codes.
func (p SHABPublication) HasLegalForm(codes []string) bool {
	if p.Content == nil {
		return false
	}
	form := ""
	if cn := p.Content.CommonsNew; cn != nil && cn.Company != nil {
		form = cn.Company.LegalForm
	}
	if form == "" {
		if ca := p.Content.CommonsActual; ca != nil && ca.Company != nil {
			form = ca.Company.LegalForm
		}
	}
	for _, c := range codes {
		if form == c {
			return true
		}
	}
	return false
}

// SHABSearchContent is the publication content of a search hit (only with
// includeContent=true): the published text and the company's new and previous
// state. HR texts name the persons entered or removed (board changes).
type SHABSearchContent struct {
	PublicationText SHABFlexText       `json:"publicationText,omitempty"`
	CommonsNew      *SHABSearchCommons `json:"commonsNew,omitempty"`
	CommonsActual   *SHABSearchCommons `json:"commonsActual,omitempty"`
	Transaction     json.RawMessage    `json:"transaction,omitempty"`
}

// SHABSearchCommons is commonsNew / commonsActual in the JSON search result.
type SHABSearchCommons struct {
	Company *SHABSearchCompany `json:"company,omitempty"`
	Purpose string             `json:"purpose,omitempty"`
}

// SHABSearchCompany is the company block in the JSON search result.
type SHABSearchCompany struct {
	Name      string       `json:"name"`
	UID       string       `json:"uid,omitempty"`
	Seat      string       `json:"seat,omitempty"`
	LegalForm string       `json:"legalForm,omitempty"`
	Address   *SHABAddress `json:"address,omitempty"`
}

// SHABFlexText is a text that the API sends either as a plain string or as a
// multilingual object; it is kept as one string (de, fr, it, en preferred in
// that order).
type SHABFlexText string

func (t *SHABFlexText) UnmarshalJSON(b []byte) error {
	if string(b) == "null" {
		*t = ""
		return nil
	}
	var s string
	if err := json.Unmarshal(b, &s); err == nil {
		*t = SHABFlexText(s)
		return nil
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		return err
	}
	for _, lang := range []string{"de", "fr", "it", "en"} {
		if v, ok := m[lang].(string); ok && v != "" {
			*t = SHABFlexText(v)
			return nil
		}
	}
	*t = ""
	return nil
}
