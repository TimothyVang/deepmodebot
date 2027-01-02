package dmb

import (
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

type BrandAuthor struct {
	Name string `json:"name,required"`
	URL  string `json:"url,required"`
}

type BrandColors struct {
	Primary    string `json:"primary,required"`
	Accent     string `json:"accent,required"`
	Background string `json:"background,required"`
	Surface    string `json:"surface,required"`
	Text       string `json:"text,required"`
	Muted      string `json:"muted,required"`
}

type BrandSpec struct {
	Name           string      `json:"name,required"`
	DisplayName    string      `json:"displayName,required"`
	Slug           string      `json:"slug,required"`
	CommandName    string      `json:"commandName,required"`
	MainSkillName  string      `json:"mainSkillName,required"`
	StackSkillName string      `json:"stackSkillName,required"`
	EnvPrefix      string      `json:"envPrefix,required"`
	BotTrigger     string      `json:"botTrigger,required"`
	Tagline        string      `json:"tagline,required"`
	Description    string      `json:"description,required"`
	Author         BrandAuthor `json:"author,required"`
	Homepage       string      `json:"homepage,required"`
	Repo           string      `json:"repo,required"`
	SupportUrl     string      `json:"supportUrl,required"`
	Colors         BrandColors `json:"colors,required"`
	Logo           string      `json:"logo,required"`
	Favicon        string      `json:"favicon,required"`
}

func brandCheck(field, value string, rule rt.Tuple2[string, string]) error {
	pattern, message := rule.A, rule.B
	if findRule(compileRule(pattern), value, 0) == nil {
		return DbError{Message: field + " " + jsonx.Encode(value) + ": " + message}
	}
	return nil
}

func brandLimit(field, value string, maxValue int) error {
	if len(value) > maxValue {
		return DbError{Message: field + " " + jsonx.Encode(value) + ": at most " + strconv.Itoa(maxValue) + " bytes"}
	}
	return nil
}

func brandValidate(b *BrandSpec) error {
	if err := brandCheck("slug", b.Slug, rt.Tuple2[string, string]{A: "^[a-z0-9][a-z0-9-]{0,22}$", B: "use 1-23 lowercase letters, digits or hyphens"}); err != nil {
		return err
	}
	for _, item := range []rt.Tuple2[string, string]{rt.Tuple2[string, string]{A: "commandName", B: b.CommandName}, rt.Tuple2[string, string]{A: "mainSkillName", B: b.MainSkillName}, rt.Tuple2[string, string]{A: "stackSkillName", B: b.StackSkillName}} {
		if err := brandCheck(item.A, item.B, rt.Tuple2[string, string]{A: "^[a-z0-9][a-z0-9-]*$", B: "use lowercase letters, digits or hyphens"}); err != nil {
			return err
		}
	}
	if err := brandCheck("envPrefix", b.EnvPrefix, rt.Tuple2[string, string]{A: "^[A-Z][A-Z0-9_]*$", B: "use uppercase letters, digits or underscores"}); err != nil {
		return err
	}
	if err := brandCheck("botTrigger", b.BotTrigger, rt.Tuple2[string, string]{A: "^[@/][a-z0-9][a-z0-9-]*$", B: "a mention or slash command, like @acme-review or /acme-review"}); err != nil {
		return err
	}
	if err := brandCheck("repo", b.Repo, rt.Tuple2[string, string]{A: "^[A-Za-z0-9-]+/[A-Za-z0-9._-]+$", B: "use owner/name"}); err != nil {
		return err
	}
	if rt.Trim(b.Author.Name) == "" || rt.Trim(b.Author.URL) == "" {
		return DbError{Message: "author: an object with name and url"}
	}
	for _, item2 := range []rt.Tuple2[string, string]{rt.Tuple2[string, string]{A: "homepage", B: b.Homepage}, rt.Tuple2[string, string]{A: "supportUrl", B: b.SupportUrl}} {
		if !strings.HasPrefix(item2.B, "http://") && !strings.HasPrefix(item2.B, "https://") {
			return DbError{Message: item2.A + " " + jsonx.Encode(item2.B) + ": a full http(s) URL"}
		}
	}
	colors, err := jsonx.Parse(jsonx.Encode(b.Colors))
	if err != nil {
		colors = jsonx.Value{}
	}
	hexValue := compileRule("^#[0-9a-fA-F]{6}$")
	for _, key := range []string{"primary", "accent", "background", "surface", "text", "muted"} {
		if findRule(hexValue, boardDisplay(colors, key, ""), 0) == nil {
			return DbError{Message: "colors." + key + ": a #rrggbb color"}
		}
	}
	hp := gapTrimEnd(b.Homepage, "/")
	url := gapTrimEnd(b.Author.URL, "/")
	parts := rt.Split(b.Repo, "/")
	if err := brandLimit("name", b.Name, 60); err != nil {
		return err
	}
	if err := brandLimit("displayName", b.DisplayName, 60); err != nil {
		return err
	}
	if err := brandLimit("commandName", b.CommandName, 64); err != nil {
		return err
	}
	if err := brandLimit("mainSkillName", b.MainSkillName, 64); err != nil {
		return err
	}
	if err := brandLimit("stackSkillName", b.StackSkillName, 64); err != nil {
		return err
	}
	if err := brandLimit("envPrefix", b.EnvPrefix, 40); err != nil {
		return err
	}
	if err := brandLimit("botTrigger", b.BotTrigger, 40); err != nil {
		return err
	}
	if err := brandLimit("homepage", hp, 200); err != nil {
		return err
	}
	if err := brandLimit("supportUrl", b.SupportUrl, 200); err != nil {
		return err
	}
	if err := brandLimit("author name", b.Author.Name, 100); err != nil {
		return err
	}
	if err := brandLimit("author url", url, 200); err != nil {
		return err
	}
	if err := brandLimit("repo owner", parts[0], 39); err != nil {
		return err
	}
	if err := brandLimit("repo name", parts[1], 100); err != nil {
		return err
	}
	b.Homepage = hp + "/"
	b.Author.URL = url
	return nil
}

func devBytes(h *Host, path string) ([]byte, error) {
	bytesValue, err := h.Fs.Read(path)
	if err != nil {
		if failure, ok := err.(sys.IoError); ok && failure.Kind == sys.NotFound {
			why := "No such file or directory (os error 2)"
			if sys.Target() == sys.Windows {
				parent, err := rt.ParentPathIn(rt.HostFlavor(), path)
				if err != nil {
					parent = "."
				}
				v, _ := h.Fs.Exists(parent)
				if v {
					why = "The system cannot find the file specified. (os error 2)"
				} else {
					why = "The system cannot find the path specified. (os error 3)"
				}
			}
			return nil, DbError{Message: path + ": " + why}
		}
		if failure2, ok2 := err.(sys.IoError); ok2 {
			return nil, DbError{Message: path + ": " + gateMapError(failure2.Kind)}
		}
	}
	return bytesValue, nil
}

func devRead(h *Host, path string) (string, error) {
	bytesValue, err := devBytes(h, path)
	if err != nil {
		return "", err
	}
	v, err := rt.Text(bytesValue)
	if err != nil {
		return "", DbError{Message: path + ": stream did not contain valid UTF-8"}
	}
	return v, nil
}

func brandSpec(h *Host, path string) (BrandSpec, error) {
	abs, err := boardReal(h, path)
	if err != nil {
		return BrandSpec{}, err
	}
	raw, err := devRead(h, abs)
	if err != nil {
		return BrandSpec{}, err
	}
	spec, err := jsonx.Decode[BrandSpec](raw)
	if err != nil {
		return BrandSpec{}, DbError{Message: abs + ": invalid brand specification"}
	}
	if err := brandValidate(&spec); err != nil {
		return BrandSpec{}, err
	}
	dir, err := rt.ParentPathIn(rt.HostFlavor(), abs)
	if err != nil {
		dir = "."
	}
	for _, item := range []rt.Tuple2[string, string]{rt.Tuple2[string, string]{A: "logo", B: spec.Logo}, rt.Tuple2[string, string]{A: "favicon", B: spec.Favicon}} {
		asset := nativeJoin(dir, item.B)
		if !fileExists(h, asset) {
			return BrandSpec{}, DbError{Message: item.A + ": " + asset + " not found"}
		}
	}
	return spec, nil
}
