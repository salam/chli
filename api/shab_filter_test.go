package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
)

func TestParseSHABSubRubrics(t *testing.T) {
	got, err := ParseSHABSubRubrics("new, mutation,HR03,loeschung")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	want := []string{"HR01", "HR02", "HR03"}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("got %v, want %v (deduplicated, in order)", got, want)
	}
	for _, alias := range []string{"neueintragung", "Neueintragung", "hr01", "creation"} {
		if got, err := ParseSHABSubRubrics(alias); err != nil || len(got) != 1 || got[0] != "HR01" {
			t.Errorf("%q → %v, %v; want HR01", alias, got, err)
		}
	}
	if _, err := ParseSHABSubRubrics("Konkurs"); err == nil {
		t.Errorf("unknown subrubric must fail")
	}
	if got, err := ParseSHABSubRubrics(""); err != nil || got != nil {
		t.Errorf("empty → %v, %v; want nil, nil", got, err)
	}
}

func TestParseSHABLegalForms(t *testing.T) {
	got, err := ParseSHABLegalForms("stiftung,0109, Fondation")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	want := []string{"0110", "0109"}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("got %v, want %v", got, want)
	}
	for _, alias := range []string{"foundation", "fondazione", "0110"} {
		if got, err := ParseSHABLegalForms(alias); err != nil || len(got) != 1 || got[0] != "0110" {
			t.Errorf("%q → %v, %v; want 0110", alias, got, err)
		}
	}
	for _, bad := range []string{"Stiftungen", "110", "01100", "x"} {
		if _, err := ParseSHABLegalForms(bad); err == nil {
			t.Errorf("%q must fail", bad)
		}
	}
}

func TestParseSHABDay(t *testing.T) {
	if err := ValidateSHABDay("2026-11-27"); err != nil {
		t.Errorf("valid day refused: %v", err)
	}
	for _, bad := range []string{"27.11.2026", "2026-13-01", "2026-02-30", "2026-1-1", "yesterday"} {
		if err := ValidateSHABDay(bad); err == nil {
			t.Errorf("%q must fail", bad)
		}
	}
}

func TestSHABSearchParams(t *testing.T) {
	// subRubrics replace rubrics: the API ignores subRubrics when rubrics is sent as well
	p := shabSearchParams(SHABSearchOptions{Keyword: "Stiftung", Rubrics: []string{"HR"}, SubRubrics: []string{"HR01", "HR02"}, Since: "2026-11-20", Until: "2026-11-27"}, 2, 50, true)
	checks := map[string]string{
		"keyword":               "Stiftung",
		"subRubrics":            "HR01,HR02",
		"publicationDate.start": "2026-11-20",
		"publicationDate.end":   "2026-11-27",
		"pageRequest.page":      "2",
		"pageRequest.size":      "50",
		"includeContent":        "true",
		"publicationStates":     "PUBLISHED,CANCELLED",
		"allowRubricSelection":  "false",
	}
	for k, v := range checks {
		if got := p.Get(k); got != v {
			t.Errorf("%s = %q, want %q", k, got, v)
		}
	}
	if p.Has("rubrics") {
		t.Errorf("rubrics must not be sent together with subRubrics, got %q", p.Get("rubrics"))
	}

	plain := shabSearchParams(SHABSearchOptions{Keyword: "Konkurs", Rubrics: []string{"KK"}}, 0, 10, false)
	if plain.Get("rubrics") != "KK" || plain.Get("includeContent") != "false" || plain.Has("publicationDate.start") || plain.Has("subRubrics") {
		t.Errorf("plain search params changed: %v", plain.Encode())
	}
	if empty := shabSearchParams(SHABSearchOptions{SubRubrics: []string{"HR01"}}, 0, 10, false); empty.Has("keyword") {
		t.Errorf("no keyword parameter without a query")
	}
}

func TestSHABFlexTextUnmarshal(t *testing.T) {
	var s struct {
		A SHABFlexText `json:"a"`
		B SHABFlexText `json:"b"`
		C SHABFlexText `json:"c"`
	}
	if err := json.Unmarshal([]byte(`{"a":"plain","b":{"fr":"texte","de":"Text"},"c":null}`), &s); err != nil {
		t.Fatal(err)
	}
	if s.A != "plain" || s.B != "Text" || s.C != "" {
		t.Errorf("got %q %q %q", s.A, s.B, s.C)
	}
}

// syntheticPub builds one search hit with content; names are fictitious.
func syntheticPub(n int, legalForm string) map[string]any {
	return map[string]any{
		"meta": map[string]any{
			"id":                fmt.Sprintf("00000000-0000-0000-0000-%012d", n),
			"rubric":            "HR",
			"subRubric":         "HR01",
			"publicationNumber": fmt.Sprintf("HR01-%010d", n),
			"publicationDate":   "2026-11-27T00:00:00.000Z",
			"title":             map[string]any{"de": fmt.Sprintf("Neueintragung Beispiel %d, Musterdorf", n)},
			"cantons":           []string{"AR"},
		},
		"content": map[string]any{
			"publicationText": fmt.Sprintf("Beispiel %d, in Musterdorf. Zweck: Förderung der Bildung.", n),
			"commonsNew": map[string]any{
				"company": map[string]any{"name": fmt.Sprintf("Beispiel %d", n), "uid": fmt.Sprintf("CHE-000.000.%03d", n), "seat": "Musterdorf", "legalForm": legalForm},
				"purpose": "Förderung der Bildung von Jugendlichen.",
			},
			"transaction": map[string]any{"registration": true},
		},
	}
}

// fakeSHAB serves pages of `perPage` hits; every third hit is a foundation (0110).
func fakeSHAB(t *testing.T, total int, requests *[]string) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		*requests = append(*requests, r.URL.RawQuery)
		q := r.URL.Query()
		page, _ := strconv.Atoi(q.Get("pageRequest.page"))
		size, _ := strconv.Atoi(q.Get("pageRequest.size"))
		if q.Get("includeContent") != "true" {
			t.Errorf("legal-form filter needs includeContent=true, got %q", q.Get("includeContent"))
		}
		content := []any{}
		for i := page * size; i < (page+1)*size && i < total; i++ {
			form := "0106"
			if i%3 == 0 {
				form = "0110"
			}
			content = append(content, syntheticPub(i, form))
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"content": content, "total": total, "pageRequest": map[string]any{"page": page, "size": size}})
	}))
}

func testClient(t *testing.T, srv *httptest.Server) *Client {
	t.Helper()
	prev := shabBaseURL
	shabBaseURL = srv.URL + "/api/v1/"
	t.Cleanup(func() { shabBaseURL = prev })
	cache, err := NewCache(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return &Client{HTTP: srv.Client(), Cache: cache, NoCache: true}
}

func TestSHABSearchFilteredByLegalForm(t *testing.T) {
	var requests []string
	srv := fakeSHAB(t, 450, &requests) // 3 raw pages of 200: 200, 200, 50
	defer srv.Close()
	c := testClient(t, srv)

	res, err := c.SHABSearchFiltered(SHABSearchOptions{SubRubrics: []string{"HR01"}, LegalForms: []string{"0110"}, Size: 200})
	if err != nil {
		t.Fatal(err)
	}
	if len(requests) != 3 {
		t.Errorf("scanned %d raw pages, want 3", len(requests))
	}
	if res.Total != 150 || len(res.Content) != 150 {
		t.Errorf("total %d, content %d; want 150 foundations", res.Total, len(res.Content))
	}
	if res.Truncated {
		t.Errorf("all raw results were scanned, truncated must be false")
	}
	for _, p := range res.Content {
		if p.Content == nil || p.Content.CommonsNew == nil || p.Content.CommonsNew.Company.LegalForm != "0110" {
			t.Fatalf("non-foundation in result: %+v", p.Meta)
		}
		if p.Content.CommonsNew.Purpose == "" || p.Content.PublicationText == "" {
			t.Fatalf("content fields missing in result: %+v", p.Content)
		}
	}
	if res.PageRequest.Size != 200 || res.PageRequest.Page != 0 {
		t.Errorf("page request %+v", res.PageRequest)
	}
}

func TestSHABSearchFilteredPagingAndCap(t *testing.T) {
	var requests []string
	srv := fakeSHAB(t, 1000, &requests)
	defer srv.Close()
	c := testClient(t, srv)

	// second filtered page of 10: matches 10..19, found on the first raw page
	res, err := c.SHABSearchFiltered(SHABSearchOptions{LegalForms: []string{"0110"}, Page: 1, Size: 10})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Content) != 10 || res.Content[0].Meta.PublicationNumber != fmt.Sprintf("HR01-%010d", 30) {
		t.Errorf("page 1 starts at %v (len %d), want the 11th foundation (raw #30)", res.Content[0].Meta.PublicationNumber, len(res.Content))
	}
	if !res.Truncated {
		t.Errorf("stopped early with more raw results left: truncated must be true")
	}

	// the scan cap stops at MaxScan raw pages and says so
	requests = nil
	res, err = c.SHABSearchFiltered(SHABSearchOptions{LegalForms: []string{"0110"}, Size: 1000, MaxScan: 2})
	if err != nil {
		t.Fatal(err)
	}
	if len(requests) != 2 || !res.Truncated || res.Scanned != 400 {
		t.Errorf("requests %d, truncated %v, scanned %d; want 2, true, 400", len(requests), res.Truncated, res.Scanned)
	}
}

func TestSHABSearchFilteredWithoutLegalFormKeepsServerPaging(t *testing.T) {
	var requests []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests = append(requests, r.URL.RawQuery)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"content":[{"meta":{"id":"a","publicationNumber":"HR02-1","subRubric":"HR02"}}],"total":7,"pageRequest":{"page":3,"size":1}}`))
	}))
	defer srv.Close()
	c := testClient(t, srv)
	res, err := c.SHABSearchFiltered(SHABSearchOptions{SubRubrics: []string{"HR02"}, Since: "2026-11-01", Page: 3, Size: 1})
	if err != nil {
		t.Fatal(err)
	}
	if len(requests) != 1 || res.Total != 7 || res.Truncated {
		t.Errorf("requests %d, total %d, truncated %v", len(requests), res.Total, res.Truncated)
	}
	if res.Content[0].Content != nil {
		t.Errorf("no content requested, none expected")
	}
}
