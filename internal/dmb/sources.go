package dmb

import (
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

type ResearchSource struct {
	ID               string   `json:"id,required"`
	Name             string   `json:"name,required"`
	Domain           string   `json:"domain,required"`
	Kind             string   `json:"kind,required"`
	URL              string   `json:"url,required"`
	Access           string   `json:"access,required"`
	Adapter          *string  `json:"adapter"`
	PeerReviewed     string   `json:"peer_reviewed,required"`
	UniversityFilter bool     `json:"university_filter,required"`
	AuthRequired     bool     `json:"auth_required,required"`
	Topics           []string `json:"topics"`
	Notes            string   `json:"notes"`
}

type ResearchCatalog struct {
	Reviewed string                   `json:"reviewed,required"`
	Presets  rt.Map[string, []string] `json:"presets,required"`
	Sources  []ResearchSource         `json:"sources,required"`
}

type SourcesOutput struct {
	Engine       string                   `json:"engine"`
	Reviewed     string                   `json:"reviewed,required"`
	TotalCatalog int                      `json:"total_catalog,required"`
	LiveAdapters int                      `json:"live_adapters"`
	Matched      int                      `json:"matched"`
	Domains      rt.Map[string, int]      `json:"domains,required"`
	Presets      rt.Map[string, []string] `json:"presets,required"`
	Sources      []ResearchSource         `json:"sources"`
}

// SetDefaults fills in the fields whose default is not the zero value.
func (v *SourcesOutput) SetDefaults() {
	v.Engine = "rust-catalog"
}

func sourceMatch(src ResearchSource, terms []string) bool {
	if len(terms) == 0 {
		return true
	}
	topics := strings.Join(src.Topics, " ")
	haystack := rt.AsciiLower(src.ID + " " + src.Name + " " + src.Domain + " " + src.Kind + " " + topics + " " + src.Notes)
	for _, term := range terms {
		if !strings.Contains(haystack, term) {
			return false
		}
	}
	return true
}

func filterSources(cat ResearchCatalog, opts rt.Map[string, string], limit int) SourcesOutput {
	domain := rt.AsciiLower(rt.Trim(optionValue(opts, "domain")))
	terms := rt.Fields(rt.AsciiLower(optionValue(opts, "query")))
	uni := optionValue(opts, "university-only") == "true"
	live := optionValue(opts, "live-only") == "true"
	peer := optionValue(opts, "peer-reviewed-only") == "true"
	out := SourcesOutput{
		Reviewed:     cat.Reviewed,
		TotalCatalog: len(cat.Sources),
		Domains:      rt.Map[string, int]{},
		Presets:      rt.Map[string, []string]{},
		Engine:       "rust-catalog",
	}
	for _, src := range cat.Sources {
		n, _ := out.Domains.Get(src.Domain)
		out.Domains.Insert(src.Domain, n+1)
		if !(src.Adapter == nil) {
			out.LiveAdapters++
		}
		if !(domain == "") && rt.AsciiLower(src.Domain) != domain {
			continue
		}
		if uni && !src.UniversityFilter || live && src.Adapter == nil || peer && src.PeerReviewed != "yes" {
			continue
		}
		if !sourceMatch(src, terms) {
			continue
		}
		out.Matched++
		if limit == 0 || out.Matched <= limit {
			out.Sources = append(out.Sources, rt.Clone(src))
		}
	}
	// Preserve the sorted map order of the reference JSON.
	var domains []string
	for _, key := range out.Domains.Keys() {
		domains = append(domains, key)
	}
	rt.Sort(domains)
	var counts rt.Map[string, int]
	for _, key2 := range domains {
		v, _ := out.Domains.Get(key2)
		counts.Insert(key2, v)
	}
	out.Domains = counts
	var presets []string
	for _, key3 := range cat.Presets.Keys() {
		presets = append(presets, key3)
	}
	rt.Sort(presets)
	for _, key4 := range presets {
		v, _ := cat.Presets.GetClone(key4)
		out.Presets.Insert(key4, v)
	}
	return out
}

func sourcesText(out SourcesOutput) string {
	var text strings.Builder
	text.WriteString("dmb-net sources: " + strconv.Itoa(out.Matched) + "/" + strconv.Itoa(out.TotalCatalog) + " matched (" + strconv.Itoa(out.LiveAdapters) + " live Blood adapters, reviewed " + out.Reviewed + ")\n")
	for _, src := range out.Sources {
		mode := rt.Or(src.Adapter, src.Access)
		var uni string
		if src.UniversityFilter {
			uni = " [uni]"
		} else {
			uni = ""
		}
		text.WriteString("  [" + src.ID + "] (" + src.Domain + " | " + mode + " | peer:" + src.PeerReviewed + uni + ") " + src.Name + " — " + src.URL + "\n")
	}
	return text.String()
}

func sourcesOutput(h *Host, args []string) (string, error) {
	opts, err := netFlags(args, []string{"domain", "query", "limit"}, []string{"json", "university-only", "live-only", "peer-reviewed-only"})
	if err != nil {
		return "", err
	}
	if optionValue(opts, "help") == "true" {
		return "Usage: dmb-net sources [--domain academic-graph|university-repo|cs-ai|biomed-clinical|econ-social-edu|physical-earth-data|standards-rfc|security-cve|packages-code|gov-legal-patents|research-labs|practitioner-web] [--query \"terms\"] [--university-only] [--live-only] [--peer-reviewed-only] [--limit 0] [--json]\n", nil
	}
	raw, ok := opts.Get("limit")
	if !ok {
		raw = "0"
	}
	limit, err := rt.ParseCount(raw)
	if err != nil {
		return "", UsageError{Message: "invalid integer value " + jsonx.Encode(raw) + " for flag --limit"}
	}
	cat, err := loadCatalog(h)
	if err != nil {
		return "", err
	}
	result := filterSources(cat, opts, limit)
	if optionValue(opts, "json") == "true" {
		json := jsonx.Encode(result)
		output, err := jsonx.Pretty(json)
		if err != nil {
			output = json
		}
		return output + "\n", nil
	}
	return sourcesText(result), nil
}

func loadCatalog(h *Host) (ResearchCatalog, error) {
	raw, err := packageAsset(h, "plugins/deepmodebot/skills/deepmodebot/assets/research-sources.json")
	if err != nil {
		return ResearchCatalog{}, UsageError{Message: "cannot locate research-sources.json"}
	}
	v, err := jsonx.Decode[ResearchCatalog](raw)
	if err != nil {
		return ResearchCatalog{}, UsageError{Message: "invalid research-sources.json"}
	}
	return v, nil
}

func researchCLI(h *Host, action string, args []string) (byte, error) {
	output, err := func() (string, error) {
		if action == "route" {
			v, err := routeOutput(h, args)
			if err != nil {
				return "", err
			}
			return v, nil
		}
		v, err := sourcesOutput(h, args)
		if err != nil {
			return "", err
		}
		return v, nil
	}()
	if err != nil {
		failure := err.(UsageError)
		h.Stdio.Eprintln("dmb-net " + action + ": " + failure.Message)
		return 1, nil
	}
	if err := h.Stdio.Write([]byte(output)); err != nil {
		return 0, err
	}
	return 0, nil
}
