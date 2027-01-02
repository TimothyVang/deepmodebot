package dmb

import (
	"encoding/hex"
	"slices"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func appLocator(row jsonx.Value, allowed []string) error {
	for _, key := range ompKeys(row) {
		if !slices.Contains(allowed, key) {
			return UsageError{Message: "unknown application field: " + key}
		}
	}
	locator := rt.Or(hookString(row, "locator"), "")
	if locator == "" || gapChars(locator) > 512 {
		return UsageError{Message: "invalid locator"}
	}
	return nil
}

func appAssertions(value jsonx.Value, required bool) error {
	rows, err := impactSummaryArray(value, "expected assertions")
	if err != nil {
		return err
	}
	if len(rows) > 100 || required && len(rows) == 0 {
		return UsageError{Message: "invalid assertion count"}
	}
	for _, row := range rows {
		if err := appLocator(row, []string{"locator", "property", "equals", "min", "max", "one_of"}); err != nil {
			return err
		}
		if !ciIn([]string{"text", "value", "count", "checked", "enabled"}, rt.Or(hookString(row, "property"), "")) {
			return UsageError{Message: "unsupported observable property"}
		}
		if len(ompKeys(row)) < 3 {
			return UsageError{Message: "assertion requires an observable predicate"}
		}
		for _, key := range []string{"min", "max"} {
			v, v2 := row.Get(key)
			if result := rt.TryOK(v, v2, rt.NotFound{}); result.Err == nil {
				if _, err := recoverNumber(result.Value); err != nil {
					return err
				}
			}
		}
		if slices.Contains(ompKeys(row), "one_of") && len(rulesRows(row, "one_of")) == 0 {
			return UsageError{Message: "one_of must be a nonempty list"}
		}
	}
	return nil
}

func appValues(row jsonx.Value, action string, desktop bool) error {
	if action != "select" && action != "fill" {
		if slices.Contains(ompKeys(row), "values") {
			return UsageError{Message: "this operation does not accept values"}
		}
		return nil
	}
	values := rulesRows(row, "values")
	if len(values) == 0 || len(values) > 100 {
		return UsageError{Message: "fill/select require a bounded values list"}
	}
	for _, item := range values {
		found := item.AsString()
		if found == nil {
			return UsageError{Message: "operation value must be text"}
		}
		text := *found
		if gapChars(text) > 256 || strings.Contains(text, "\x00") {
			return UsageError{Message: "invalid operation value"}
		}
		if desktop && action == "select" && !gapDigits(text) {
			return UsageError{Message: "expected list index"}
		}
	}
	return nil
}

func appOperations(spec jsonx.Value, desktop bool) error {
	ops := rulesRows(spec, "operations")
	if len(ops) == 0 || len(ops) > 100 {
		return UsageError{Message: "subject requires 1..100 named operations"}
	}
	var allowed []string
	if desktop {
		allowed = []string{"invoke", "fill", "select"}
	} else {
		allowed = []string{"click", "fill", "check", "uncheck", "select"}
	}
	var names rt.Set[string]
	for _, op := range ops {
		if err := appLocator(op, []string{"name", "action", "locator", "values", "after"}); err != nil {
			return err
		}
		name := rt.Or(hookString(op, "name"), "")
		if !outcomeSlug(name) || len(name) > 80 || !names.Insert(name) {
			return UsageError{Message: "expected unique operation slugs"}
		}
		action := rt.Or(hookString(op, "action"), "")
		if !slices.Contains(allowed, action) {
			return UsageError{Message: "operation is not an allowed application-native action"}
		}
		if err := appValues(op, action, desktop); err != nil {
			return err
		}
		v, v2 := op.Get("after")
		if result := rt.TryOK(v, v2, rt.NotFound{}); result.Err == nil {
			if err := appAssertions(result.Value, false); err != nil {
				return err
			}
		}
	}
	return nil
}

func appEntry(h *Host, root string, spec jsonx.Value) error {
	path := rt.Or(hookString(spec, "entry"), "")
	scratch := nativeJoin(root, ".scratch")
	ok := !rt.IsAbsolute(path)
	if !ok {
		v, _ := inside(h, path, scratch)
		ok = !v
	}
	if ok {
		return UsageError{Message: "subject entry must be inside repository .scratch"}
	}
	info, err := h.Fs.Lstat(path)
	if err != nil {
		return UsageError{Message: "missing subject entry"}
	}
	if info.Kind != sys.KindFile || info.Len > 1048576 {
		return UsageError{Message: "expected regular subject entry of at most 1 MiB"}
	}
	bytesValue, err := wfSnapshotBytes(h, path, info.Len)
	if err != nil {
		return err
	}
	if hex.EncodeToString(rt.SHA256(bytesValue)) != rt.Or(hookString(spec, "sha256"), "") {
		return UsageError{Message: "subject entry identity changed"}
	}
	return nil
}

func appSubject(h *Host, root, target string, spec jsonx.Value, trust bool) error {
	id := rt.Or(hookString(spec, "id"), "")
	version, _ := spec.Get("schema")
	if len(ompKeys(spec)) != 7 || !evalInteger(version) || !rt.Equal(version.AsInt(), new(1)) || !outcomeSlug(id) || len(id) > 80 {
		return UsageError{Message: "expected schema-1 subject identity, operations and invariants"}
	}
	if !rt.Equal(hookString(spec, "target"), new(target)) {
		return UsageError{Message: "subject target does not match requested adapter"}
	}
	if target == "desktop" && !trust {
		return UsageError{Message: "operator Tk source requires explicit --trust-desktop-entrypoint"}
	}
	if err := appEntry(h, root, spec); err != nil {
		return err
	}
	v, _ := spec.Get("invariants")
	if err := appAssertions(v, true); err != nil {
		return err
	}
	if err := appOperations(spec, target == "desktop"); err != nil {
		return err
	}
	return nil
}

func appSubjectActions(spec jsonx.Value, actions []jsonx.Value) error {
	var ops rt.Map[string, []string]
	for _, op := range rulesRows(spec, "operations") {
		var values []string
		for _, item := range rulesRows(op, "values") {
			values = append(values, rt.Or(item.AsString(), ""))
		}
		ops.Insert(boardDisplay(op, "name", ""), values)
	}
	for _, row := range actions {
		name := rt.Or(hookString(row, "op"), "")
		values, ok := ops.GetClone(name)
		if !ok {
			return UsageError{Message: "replay operation is not in subject allowlist"}
		}
		var fields int
		if len(values) == 0 {
			fields = 1
		} else {
			fields = 2
		}
		if len(ompKeys(row)) != fields {
			return UsageError{Message: "unexpected replay fields"}
		}
		if len(values) == 0 {
			continue
		}
		found := hookString(row, "value")
		if found == nil {
			return UsageError{Message: "missing replay value"}
		}
		value := *found
		if !slices.Contains(values, value) {
			return UsageError{Message: "replay values are outside subject operation contract"}
		}
	}
	return nil
}
