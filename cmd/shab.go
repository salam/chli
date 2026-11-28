package cmd

import (
	"fmt"
	"os"
	"strings"

	"github.com/matthiasak/chli/api"
	"github.com/matthiasak/chli/output"
	"github.com/spf13/cobra"
)

var shabCmd = &cobra.Command{
	Use:   "shab",
	Short: "Swiss Official Gazette (SHAB/FOSC) publications",
	Long:  "Search and view publications from the Swiss Official Gazette of Commerce (Schweizerisches Handelsamtsblatt).",
}

var shabSearchCmd = &cobra.Command{
	Use:   "search [query]",
	Short: "Search SHAB publications",
	Long: `Search SHAB publications by keyword, rubric, subrubric, period and legal form.

The query may be left out when a filter is given, e.g. all new foundations of a week:
  chli shab search --subrubric new --legal-form stiftung --since 2026-11-20 --until 2026-11-27 --json

--subrubric replaces --rubric (HR01 = Neueintragung, HR02 = Mutation, HR03 = Löschung).
--legal-form is filtered on the client side (the SHAB API has no such filter): chli reads
raw pages of 200 with content until --size matches are found (at most --max-scan pages);
the JSON result then carries "scanned" and, if raw results were left unread, "truncated".
--content (implied by --legal-form) adds publicationText, commonsNew/commonsActual
(company, purpose) and transaction to every hit. JSON: the global --json flag, or any
non-interactive output.`,
	Args: cobra.ArbitraryArgs,
	RunE: func(cmd *cobra.Command, args []string) error {
		opts, err := shabSearchOptions(cmd, args)
		if err != nil {
			return err
		}

		client, err := api.NewClient()
		if err != nil {
			output.Error(err.Error())
			os.Exit(1)
		}
		client.NoCache = noCache
		client.Refresh = refresh

		var result *api.SHABSearchResult
		if opts.Filtered() || opts.Content {
			result, err = client.SHABSearchFiltered(opts)
		} else {
			result, err = client.SHABSearch(opts.Keyword, opts.Rubrics, opts.Page, opts.Size)
		}
		if err != nil {
			output.Error(err.Error())
			os.Exit(1)
		}

		if output.ForceJSON || !output.IsInteractive() {
			output.JSON(result)
			return nil
		}

		if len(opts.LegalForms) > 0 {
			fmt.Printf("Found %d publications with legal form %s among %d scanned (page %d, showing %d)\n",
				result.Total, strings.Join(opts.LegalForms, ","), result.Scanned, result.PageRequest.Page, len(result.Content))
			if result.Truncated {
				fmt.Println("More raw results were not scanned (raise --max-scan or narrow --since/--until).")
			}
			fmt.Println()
		} else {
			fmt.Printf("Found %d publications (page %d, showing %d)\n\n",
				result.Total, result.PageRequest.Page, len(result.Content))
		}

		if len(result.Content) == 0 {
			fmt.Println("No results.")
			return nil
		}

		headers := []string{"Number", "Rubric", "Title", "Date", "Canton", "URL"}
		rows := make([][]string, 0, len(result.Content))
		for _, pub := range result.Content {
			m := pub.Meta
			title := output.Truncate(m.Title.Pick(output.Lang), 60)
			date := ""
			if len(m.PublicationDate) >= 10 {
				date = m.PublicationDate[:10]
			}
			cantons := strings.Join(m.Cantons, ",")
			url := api.SHABPublicationURL(m.ID)
			rows = append(rows, []string{
				m.PublicationNumber,
				m.Rubric,
				title,
				date,
				cantons,
				output.Hyperlink(url, m.PublicationNumber),
			})
		}
		output.Table(headers, rows)
		fmt.Println("\nUse: chli shab publication <number> for details")
		return nil
	},
}

// addShabSearchFlags registers the search flags (also used by the tests).
func addShabSearchFlags(c *cobra.Command) {
	c.Flags().String("rubric", "", "Filter by rubric codes (comma-separated, e.g. HR,SB)")
	c.Flags().String("subrubric", "", "Filter by subrubric: HR01/new, HR02/mutation, HR03/deletion (comma-separated; replaces --rubric)")
	c.Flags().String("since", "", "Publication date from (YYYY-MM-DD, inclusive)")
	c.Flags().String("until", "", "Publication date until (YYYY-MM-DD, inclusive)")
	c.Flags().String("legal-form", "", "Filter by legal form: stiftung, verein, ag, gmbh, genossenschaft or a code such as 0110 (client-side, implies --content)")
	c.Flags().Bool("content", false, "Include the publication content (text, company, purpose, transaction) in the result")
	c.Flags().Int("max-scan", 25, "With --legal-form: raw pages of 200 scanned at most")
	c.Flags().Int("page", 0, "Page number (0-based)")
	c.Flags().Int("size", 10, "Results per page")
}

// shabSearchOptions reads and checks the search flags. A query is required
// unless a filter (subrubric, period, legal form) narrows the search.
func shabSearchOptions(cmd *cobra.Command, args []string) (api.SHABSearchOptions, error) {
	f := cmd.Flags()
	rubricFlag, _ := f.GetString("rubric")
	subFlag, _ := f.GetString("subrubric")
	since, _ := f.GetString("since")
	until, _ := f.GetString("until")
	legalFlag, _ := f.GetString("legal-form")
	content, _ := f.GetBool("content")
	maxScan, _ := f.GetInt("max-scan")
	page, _ := f.GetInt("page")
	size, _ := f.GetInt("size")

	o := api.SHABSearchOptions{Keyword: strings.TrimSpace(strings.Join(args, " ")), Since: since, Until: until, Content: content, Page: page, Size: size, MaxScan: maxScan}
	if rubricFlag != "" {
		o.Rubrics = strings.Split(rubricFlag, ",")
	}
	var err error
	if o.SubRubrics, err = api.ParseSHABSubRubrics(subFlag); err != nil {
		return o, err
	}
	if o.LegalForms, err = api.ParseSHABLegalForms(legalFlag); err != nil {
		return o, err
	}
	for _, d := range []struct{ name, day string }{{"--since", since}, {"--until", until}} {
		if d.day == "" {
			continue
		}
		if err := api.ValidateSHABDay(d.day); err != nil {
			return o, fmt.Errorf("%s: %w", d.name, err)
		}
	}
	if since != "" && until != "" && since > until {
		return o, fmt.Errorf("--since %s is after --until %s", since, until)
	}
	if page < 0 || size <= 0 || maxScan <= 0 {
		return o, fmt.Errorf("--page must be ≥ 0, --size and --max-scan > 0")
	}
	if len(o.LegalForms) > 0 {
		o.Content = true
	}
	if o.Keyword == "" && !o.Filtered() {
		return o, fmt.Errorf("a query is required unless --subrubric, --since, --until or --legal-form is given")
	}
	return o, nil
}

var shabPublicationCmd = &cobra.Command{
	Use:   "publication <number>",
	Short: "Fetch a single SHAB publication by number or UUID",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		client, err := api.NewClient()
		if err != nil {
			output.Error(err.Error())
			os.Exit(1)
		}
		client.NoCache = noCache
		client.Refresh = refresh

		id, err := client.SHABResolveID(args[0])
		if err != nil {
			output.Error(err.Error())
			os.Exit(1)
		}

		pub, raw, err := client.SHABPublicationParsed(id)
		if err != nil {
			output.Error(err.Error())
			os.Exit(1)
		}

		if output.ForceJSON || !output.IsInteractive() {
			tree, mapErr := api.XMLToMap(raw)
			if mapErr != nil {
				output.Error(mapErr.Error())
				os.Exit(1)
			}
			output.JSON(tree)
			return nil
		}

		// Fall back to raw XML if parsing failed
		if pub == nil {
			fmt.Println(string(raw))
			return nil
		}

		// Interactive display
		m := pub.Meta
		url := api.SHABPublicationURL(m.ID)

		if m.PublicationNumber != "" {
			fmt.Printf("Publication:  %s\n", m.PublicationNumber)
		}
		if m.PublicationDate != "" {
			fmt.Printf("Date:         %s\n", m.PublicationDate)
		}
		if m.Rubric != "" {
			label := m.Rubric
			if m.SubRubric != "" {
				label += " / " + m.SubRubric
			}
			fmt.Printf("Rubric:       %s\n", label)
		}
		if m.Cantons != "" {
			fmt.Printf("Cantons:      %s\n", m.Cantons)
		}
		if title := m.Title.Pick(output.Lang); title != "" {
			fmt.Printf("Title:        %s\n", title)
		}
		if m.RegistrationOffice != nil && m.RegistrationOffice.DisplayName != "" {
			fmt.Printf("Office:       %s\n", m.RegistrationOffice.DisplayName)
		}
		if url != "" {
			fmt.Printf("URL:          %s\n", output.Hyperlink(url, url))
		}
		fmt.Println()

		if cn := pub.Content.CommonsNew; cn != nil && cn.Company != nil {
			co := cn.Company
			fmt.Printf("Company:      %s", co.Name)
			if co.UID != "" {
				fmt.Printf("  (%s)", co.UID)
			}
			fmt.Println()
			if co.Seat != "" || co.LegalForm != "" {
				line := co.Seat
				if co.LegalForm != "" {
					if line != "" {
						line += "  "
					}
					line += "legal form " + co.LegalForm
				}
				fmt.Printf("Seat:         %s\n", line)
			}
			if a := co.Address; a != nil {
				parts := []string{}
				if a.Street != "" {
					s := a.Street
					if a.HouseNumber != "" {
						s += " " + a.HouseNumber
					}
					parts = append(parts, s)
				}
				if a.SwissZipCode != "" || a.Town != "" {
					parts = append(parts, strings.TrimSpace(a.SwissZipCode+" "+a.Town))
				}
				if len(parts) > 0 {
					fmt.Printf("Address:      %s\n", strings.Join(parts, ", "))
				}
			}
			if cn.Revision != nil && cn.Revision.RevisionCompany != nil {
				rc := cn.Revision.RevisionCompany
				line := rc.Name
				if rc.UID != "" {
					line += "  (" + rc.UID + ")"
				}
				fmt.Printf("Auditor:      %s\n", line)
			}
			fmt.Println()
		}

		if tx := pub.Content.Transaction; tx != nil && tx.Update != nil {
			if labels := tx.Update.Changements.ChangedLabels(); len(labels) > 0 {
				fmt.Printf("Changes:      %s\n\n", strings.Join(labels, ", "))
			}
		}

		if diff, _ := cmd.Flags().GetBool("diff"); diff {
			printDiff(diffCommons(pub.Content.CommonsActual, pub.Content.CommonsNew))
			fmt.Println()
		}

		text := pub.Content.PublicationText.PickText(output.Lang)
		if text == "" && pub.Content.Message != "" {
			text = pub.Content.Message
		}
		if text != "" {
			fmt.Println(strings.TrimSpace(text))
		} else {
			fmt.Println(string(raw))
		}
		return nil
	},
}

var shabRubricsCmd = &cobra.Command{
	Use:   "rubrics",
	Short: "List all SHAB rubric codes",
	RunE: func(cmd *cobra.Command, args []string) error {
		type rubricEntry struct {
			Code string
			Name string
		}
		rubrics := []rubricEntry{
			{"HR", "Handelsregister"},
			{"SB", "Schuldbetreibung/Konkurs"},
			{"KK", "Konkurse"},
			{"AB", "Amtliche Bekanntmachungen"},
			{"AW", "Amtliche Warnungen"},
			{"BB", "Bundesblatt"},
			{"EK", "Eidg. Kommissionen"},
			{"ES", "Eidg. Steuerverwaltung"},
			{"FM", "Finanzmarktaufsicht"},
			{"LS", "Liegenschaftsschaetzungen"},
			{"NA", "Nachlassverfahren"},
			{"SR", "Sozialversicherungsrecht"},
			{"UP", "Umweltschutz"},
			{"UV", "Urheberrecht"},
			{"AZ", "Other"},
			{"BH", "Bundesamt fuer Gesundheit"},
		}

		if output.ForceJSON || !output.IsInteractive() {
			output.JSON(rubrics)
			return nil
		}

		headers := []string{"Code", "Description"}
		rows := make([][]string, 0, len(rubrics))
		for _, r := range rubrics {
			rows = append(rows, []string{r.Code, r.Name})
		}
		output.Table(headers, rows)
		return nil
	},
}

func init() {
	addShabSearchFlags(shabSearchCmd)

	shabPublicationCmd.Flags().Bool("diff", false, "Show field-level diff between previous and current state (HR only)")

	shabCmd.AddCommand(shabSearchCmd)
	shabCmd.AddCommand(shabPublicationCmd)
	shabCmd.AddCommand(shabRubricsCmd)
	rootCmd.AddCommand(shabCmd)
}
