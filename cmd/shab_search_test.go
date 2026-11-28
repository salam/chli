package cmd

import (
	"fmt"
	"testing"

	"github.com/spf13/cobra"
)

func newSearchFlags(t *testing.T, set map[string]string) *cobra.Command {
	t.Helper()
	c := &cobra.Command{Use: "search"}
	addShabSearchFlags(c)
	for k, v := range set {
		if err := c.Flags().Set(k, v); err != nil {
			t.Fatalf("set --%s: %v", k, err)
		}
	}
	return c
}

func TestShabSearchOptionsFilters(t *testing.T) {
	c := newSearchFlags(t, map[string]string{"subrubric": "new", "legal-form": "stiftung", "since": "2026-11-20", "until": "2026-11-27", "size": "200"})
	o, err := shabSearchOptions(c, nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if fmt.Sprint(o.SubRubrics) != "[HR01]" || fmt.Sprint(o.LegalForms) != "[0110]" || o.Since != "2026-11-20" || o.Until != "2026-11-27" || o.Size != 200 || o.Keyword != "" {
		t.Errorf("options %+v", o)
	}
}

func TestShabSearchOptionsNeedsQueryOrFilter(t *testing.T) {
	if _, err := shabSearchOptions(newSearchFlags(t, nil), nil); err == nil {
		t.Errorf("no query and no filter must fail")
	}
	if _, err := shabSearchOptions(newSearchFlags(t, map[string]string{"rubric": "HR"}), nil); err == nil {
		t.Errorf("a rubric alone is no filter (it would list the whole register)")
	}
	o, err := shabSearchOptions(newSearchFlags(t, map[string]string{"rubric": "HR,KK"}), []string{"Muster", "AG"})
	if err != nil || o.Keyword != "Muster AG" || fmt.Sprint(o.Rubrics) != "[HR KK]" {
		t.Errorf("plain search: %+v, %v", o, err)
	}
}

func TestShabSearchOptionsRejectsBadInput(t *testing.T) {
	cases := []map[string]string{
		{"since": "27.11.2026"},
		{"until": "2026-02-30"},
		{"since": "2026-11-27", "until": "2026-11-01"},
		{"subrubric": "konkurs"},
		{"legal-form": "stiftungen"},
	}
	for _, set := range cases {
		if _, err := shabSearchOptions(newSearchFlags(t, set), []string{"x"}); err == nil {
			t.Errorf("%v must fail", set)
		}
	}
}
