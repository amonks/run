package main

import (
	"flag"
	"fmt"
	"reflect"
	"slices"
	"strings"

	"github.com/muesli/reflow/indent"
	"github.com/muesli/reflow/wordwrap"
)

// mode describes a group of related CLI flags and their help presentation.
type mode struct {
	name        string
	description string
	usage       string        // e.g. "run [flags] <task>" — shown before flags
	examples    []string      // e.g. "run -session=<name> -status" — shown before flags
	inv         any           // struct with flag/pos tags; the invocation type
	after       func() string // if set, rendered after flags
}

func invValue(inv any) (reflect.Value, reflect.Type) {
	rv := reflect.ValueOf(inv)
	if rv.Kind() == reflect.Pointer {
		rv = rv.Elem()
	}
	return rv, rv.Type()
}

func parseAliases(tag string) []string {
	if tag == "" {
		return nil
	}
	var out []string
	for part := range strings.SplitSeq(tag, ",") {
		part = strings.TrimSpace(part)
		if part != "" {
			out = append(out, part)
		}
	}
	return out
}

// registerFlags walks all modes, reflects over their inv structs, and
// registers each flag (and any aliases) on fs. When the same flag name appears
// in multiple modes, it is registered once and all struct fields sharing that
// name are synced after parsing via syncSharedFlags.
func registerFlags(fs *flag.FlagSet, modes []mode) {
	registered := map[string]bool{}
	for i := range modes {
		m := &modes[i]
		if m.inv == nil {
			continue
		}
		rv, rt := invValue(m.inv)
		if !rv.CanAddr() {
			panic(fmt.Sprintf("mode %q inv must be a pointer to a struct", m.name))
		}
		for j := 0; j < rt.NumField(); j++ {
			field := rt.Field(j)
			flagName := field.Tag.Get("flag")
			if flagName == "" || registered[flagName] {
				continue
			}
			usage := field.Tag.Get("usage")
			defValue := field.Tag.Get("default")
			aliases := parseAliases(field.Tag.Get("alias"))
			names := append([]string{flagName}, aliases...)
			fv := rv.Field(j)
			for _, name := range names {
				if registered[name] {
					continue
				}
				registered[name] = true
				switch field.Type.Kind() {
				case reflect.String:
					fs.StringVar(fv.Addr().Interface().(*string), name, defValue, usage)
				case reflect.Bool:
					fs.BoolVar(fv.Addr().Interface().(*bool), name, false, usage)
				case reflect.Slice:
					if field.Type.Elem().Kind() == reflect.String {
						ptr := fv.Addr().Interface().(*[]string)
						fs.Func(name, usage, func(s string) error {
							*ptr = append(*ptr, s)
							return nil
						})
					}
				}
			}
		}
	}
}

// syncSharedFlags copies parsed flag values to all inv struct fields that
// share the same flag name. Because aliases share the same underlying Value
// pointer as their canonical flag, reading f.Value.String() from the canonical
// flag reflects whichever of the canonical flag or alias was set last without
// clobbering it back to DefValue. Call after fs.Parse().
func syncSharedFlags(fs *flag.FlagSet, modes []mode) {
	for i := range modes {
		m := &modes[i]
		if m.inv == nil {
			continue
		}
		rv, rt := invValue(m.inv)
		for j := 0; j < rt.NumField(); j++ {
			field := rt.Field(j)
			flagName := field.Tag.Get("flag")
			if flagName == "" {
				continue
			}
			f := fs.Lookup(flagName)
			if f == nil {
				continue
			}
			val := f.Value.String()
			fv := rv.Field(j)
			switch field.Type.Kind() {
			case reflect.String:
				fv.SetString(val)
			case reflect.Bool:
				fv.SetBool(val == "true")
			}
		}
	}
}

// parseInterspersed parses flags appearing anywhere in args (before or after
// positional arguments), stopping flag recognition at "--". It returns all
// positional arguments in order along with how many times each defined flag
// name appeared on the command line.
func parseInterspersed(fs *flag.FlagSet, args []string) ([]string, map[string]int, error) {
	type boolFlagger interface {
		IsBoolFlag() bool
	}

	var (
		flagArgs []string
		pos      []string
		counts   = map[string]int{}
	)

	for i := 0; i < len(args); i++ {
		s := args[i]
		if s == "--" {
			pos = append(pos, args[i+1:]...)
			break
		}
		if len(s) < 2 || s[0] != '-' {
			pos = append(pos, s)
			continue
		}

		numMinuses := 1
		if s[1] == '-' {
			numMinuses = 2
		}
		name := s[numMinuses:]
		if len(name) == 0 || name[0] == '-' || name[0] == '=' {
			// Pass malformed flag syntax to fs.Parse so flag reports its exact error.
			flagArgs = append(flagArgs, s)
			continue
		}

		flagName, _, hasEq := strings.Cut(name, "=")
		f := fs.Lookup(flagName)
		if f == nil {
			// Unknown flag or -h; let fs.Parse return ErrHelp or its standard error.
			flagArgs = append(flagArgs, s)
			continue
		}
		counts[f.Name]++

		if bv, ok := f.Value.(boolFlagger); ok && bv.IsBoolFlag() {
			flagArgs = append(flagArgs, s)
			continue
		}

		flagArgs = append(flagArgs, s)
		if !hasEq && i+1 < len(args) {
			i++
			flagArgs = append(flagArgs, args[i])
		}
	}

	if err := fs.Parse(flagArgs); err != nil {
		return nil, nil, err
	}
	return pos, counts, nil
}

// visitedFlags returns the set of flag names explicitly passed on the command
// line.
func visitedFlags(fs *flag.FlagSet) map[string]bool {
	setFlags := map[string]bool{}
	fs.Visit(func(f *flag.Flag) {
		setFlags[f.Name] = true
	})
	return setFlags
}

type requiredFlagGroup struct {
	canonical string
	names     []string
}

type modeFieldInfo struct {
	flags          map[string]bool
	requiredFlags  []requiredFlagGroup
	hasPos         bool
	hasRequiredPos bool
}

func inspectModeFields(m *mode) modeFieldInfo {
	info := modeFieldInfo{
		flags: map[string]bool{},
	}
	if m.inv == nil {
		return info
	}
	_, rt := invValue(m.inv)
	for field := range rt.Fields() {
		if flagName := field.Tag.Get("flag"); flagName != "" {
			aliases := parseAliases(field.Tag.Get("alias"))
			names := append([]string{flagName}, aliases...)
			for _, name := range names {
				info.flags[name] = true
			}
			if field.Tag.Get("required") == "true" {
				info.requiredFlags = append(info.requiredFlags, requiredFlagGroup{
					canonical: flagName,
					names:     names,
				})
			}
		}
		if field.Tag.Get("pos") != "" {
			info.hasPos = true
			if field.Tag.Get("required") == "true" {
				info.hasRequiredPos = true
			}
		}
	}
	return info
}

func (info modeFieldInfo) acceptsFlags(setFlags map[string]bool) bool {
	for name := range setFlags {
		if !info.flags[name] {
			return false
		}
	}
	return true
}

func (info modeFieldInfo) missingRequiredFlag(setFlags map[string]bool) string {
	for _, grp := range info.requiredFlags {
		found := false
		for _, name := range grp.names {
			if setFlags[name] {
				found = true
				break
			}
		}
		if !found {
			return grp.canonical
		}
	}
	return ""
}

// resolveMode determines which mode the user intended based on the flags
// that were set and whether a positional argument is present. Returns nil
// if no unique mode matches.
func resolveMode(modes []mode, setFlags map[string]bool, posArg string) *mode {
	var matches []*mode
	for i := range modes {
		m := &modes[i]
		if matchesMode(m, setFlags, posArg) {
			matches = append(matches, m)
		}
	}

	if len(matches) == 1 {
		return matches[0]
	}
	return nil
}

// matchesMode returns true if the given set of flags and positional arg
// form a valid (and complete) invocation for this mode.
func matchesMode(m *mode, setFlags map[string]bool, posArg string) bool {
	if m.inv == nil {
		return false
	}
	info := inspectModeFields(m)

	// Check that no set flags are outside this mode.
	if !info.acceptsFlags(setFlags) {
		return false
	}

	// If the mode has a required positional and it's missing, no match.
	if info.hasRequiredPos && posArg == "" {
		return false
	}

	// If there's a positional arg but this mode doesn't accept one, no match.
	if posArg != "" && !info.hasPos {
		return false
	}

	// The mode must have some signal — either all required flags are set,
	// a required positional is present, or at least one flag is set.
	if len(info.requiredFlags) > 0 {
		return info.missingRequiredFlag(setFlags) == ""
	}
	if info.hasRequiredPos {
		return posArg != ""
	}
	// For modes where nothing is required (like Info), at least one
	// flag must be set.
	for name := range setFlags {
		if info.flags[name] {
			return true
		}
	}
	return false
}

// diagnoseModeError returns a clear, specific message explaining why no mode
// matched the caller's flags and positional argument.
func diagnoseModeError(modes []mode, setFlags map[string]bool, posArg string) string {
	var flagCompatible []*mode
	for i := range modes {
		info := inspectModeFields(&modes[i])
		if info.acceptsFlags(setFlags) {
			flagCompatible = append(flagCompatible, &modes[i])
		}
	}

	if len(flagCompatible) == 0 {
		return fmt.Sprintf("incompatible flags: %s", formatFlagList(setFlags))
	}

	if len(flagCompatible) == 1 {
		info := inspectModeFields(flagCompatible[0])
		if posArg != "" && !info.hasPos {
			return fmt.Sprintf("unexpected argument %q with %s", posArg, formatFlagList(setFlags))
		}
		if missing := info.missingRequiredFlag(setFlags); missing != "" {
			return fmt.Sprintf("-%s is required with %s", missing, formatFlagList(setFlags))
		}
		if info.hasRequiredPos && posArg == "" {
			return fmt.Sprintf("missing required <task> argument with %s", formatFlagList(setFlags))
		}
	}

	return fmt.Sprintf("missing task or mode flag (e.g. <task>, -list, or -session) with %s", formatFlagList(setFlags))
}

func formatFlagList(setFlags map[string]bool) string {
	names := make([]string, 0, len(setFlags))
	for name := range setFlags {
		names = append(names, "-"+name)
	}
	slices.Sort(names)
	return strings.Join(names, ", ")
}

// renderHelp generates the full help text from the mode definitions.
func renderHelp(fs *flag.FlagSet, modes []mode, styles cliStyles) string {
	var b strings.Builder
	b.WriteString("Run executes collections of tasks defined in tasks.toml files.\n")
	b.WriteString("For documentation and the latest version, please visit GitHub:\n")
	b.WriteString("\n")
	b.WriteString("  https://monks.co/run\n")
	for _, m := range modes {
		b.WriteString("\n")
		b.WriteString(renderModeHelp(fs, m, styles))
	}
	return b.String()
}

// renderModeHelp generates the help section for a single mode.
func renderModeHelp(fs *flag.FlagSet, m mode, styles cliStyles) string {
	var b strings.Builder
	fmt.Fprintln(&b, styles.header(m.name))

	if m.description != "" {
		b.WriteString(indent.String(wordwrap.String(m.description, 68), 2) + "\n")
		b.WriteString("\n")
	}

	if m.usage != "" {
		b.WriteString("  " + m.usage + "\n")
		b.WriteString("\n")
	}

	if len(m.examples) > 0 {
		for _, ex := range m.examples {
			b.WriteString("  " + ex + "\n")
		}
		b.WriteString("\n")
	}

	// Render flags from the inv struct.
	if m.inv != nil {
		_, rt := invValue(m.inv)
		for field := range rt.Fields() {
			flagName := field.Tag.Get("flag")
			if flagName == "" {
				continue
			}
			f := fs.Lookup(flagName)
			if f == nil {
				continue
			}
			renderFlagEntry(&b, f, parseAliases(field.Tag.Get("alias")))
		}
	}

	if m.after != nil {
		b.WriteString("\n")
		b.WriteString(m.after())
	}
	return b.String()
}

// renderFlagEntry renders a single flag (and any aliases) in the standard
// indented format.
func renderFlagEntry(b *strings.Builder, f *flag.Flag, aliases []string) {
	name, usage := flag.UnquoteUsage(f)
	fmt.Fprintf(b, "  -%s", f.Name)
	if len(name) > 0 {
		b.WriteString("=")
		b.WriteString(name)
	}
	for _, alias := range aliases {
		fmt.Fprintf(b, ", -%s", alias)
		if len(name) > 0 {
			b.WriteString("=")
			b.WriteString(name)
		}
	}
	if !isZeroValue(f, f.DefValue) {
		fmt.Fprintf(b, " (default %q)", f.DefValue)
	}
	b.WriteString("\n")

	usage = strings.ReplaceAll(usage, "\n", "\n    \t")
	usage = wordwrap.String(usage, 52)
	usage = indent.String(usage, 8)
	b.WriteString(usage)
	b.WriteString("\n")
}

// isZeroValue determines whether the string represents the zero
// value for a flag.
func isZeroValue(f *flag.Flag, value string) bool {
	typ := reflect.TypeOf(f.Value)
	var z reflect.Value
	if typ.Kind() == reflect.Pointer {
		z = reflect.New(typ.Elem())
	} else {
		z = reflect.Zero(typ)
	}
	return value == z.Interface().(flag.Value).String()
}

// setPositional sets the positional arg value on the inv struct.
func setPositional(m *mode, posArg string) {
	if m.inv == nil || posArg == "" {
		return
	}
	rv, rt := invValue(m.inv)
	for j := 0; j < rt.NumField(); j++ {
		field := rt.Field(j)
		if field.Tag.Get("pos") != "" {
			rv.Field(j).SetString(posArg)
			return
		}
	}
}
