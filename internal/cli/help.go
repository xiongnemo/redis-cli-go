package cli

import (
	"sort"
	"strings"

	"github.com/xiongnemo/redis-cli-go/internal/hiredis"
	"github.com/xiongnemo/redis-cli-go/internal/sds"
)

type argType int

const (
	argTypeString argType = iota
	argTypeInteger
	argTypeDouble
	argTypeKey
	argTypePattern
	argTypeUnixTime
	argTypePureToken
	argTypeOneof
	argTypeBlock
)

const (
	argOptional      = 1 << 0
	argMultiple      = 1 << 1
	argMultipleToken = 1 << 2
)

// cliCommandArg is an argument's syntax, and how far input matched it.
type cliCommandArg struct {
	name        string
	typ         argType
	token       *string
	since       *string
	flags       int
	subargs     []cliCommandArg
	displayText *string

	matched      int
	matchedToken bool
	matchedName  bool
	matchedAll   bool
}

// commandDocs is a command's documentation.
type commandDocs struct {
	name        string
	summary     string
	hasSummary  bool
	group       string
	since       string
	hasSince    bool
	args        []cliCommandArg
	hasArgs     bool
	subcommands []commandDocs
	params      *string
}

const (
	helpCommand = 1
	helpGroup   = 2
)

type helpEntry struct {
	typ  int
	argv []string
	full string
	docs commandDocs
}

// cloneArgs copies an argument table, so matching can mark it.
func cloneArgs(args []cliCommandArg) []cliCommandArg {
	if args == nil {
		return nil
	}
	out := make([]cliCommandArg, len(args))
	copy(out, args)
	for i := range out {
		out[i].subargs = cloneArgs(out[i].subargs)
	}
	return out
}

// cliLegacyIntegrateHelp adds, for servers without COMMAND DOCS, the
// commands COMMAND lists that the built-in table lacks.
func (c *CLI) cliLegacyIntegrateHelp() {
	if !c.cliConnect(ccQuiet) {
		return
	}
	reply := c.ctx.Command("COMMAND")
	if reply == nil || reply.Type != hiredis.Array {
		return
	}
	for _, entry := range reply.Element {
		if entry.Type != hiredis.Array || len(entry.Element) < 4 ||
			entry.Element[0].Type != hiredis.String ||
			entry.Element[1].Type != hiredis.Integer ||
			entry.Element[3].Type != hiredis.Integer {
			return
		}
		cmdname := cstr(entry.Element[0].Str)
		found := false
		for _, he := range c.help {
			if strings.EqualFold(he.argv[0], cmdname) {
				found = true
				break
			}
		}
		if found {
			continue
		}
		name := strings.ToUpper(cmdname)
		params := ""
		args := entry.Element[1].Integer
		if args < 0 {
			args = -args
		}
		args--
		if entry.Element[3].Integer == 1 {
			params += "key "
			args--
		}
		for ; args > 0; args-- {
			params += "arg "
		}
		if entry.Element[1].Integer < 0 {
			params += "...options..."
		}
		c.help = append(c.help, helpEntry{
			typ: helpCommand, argv: []string{name}, full: name,
			docs: commandDocs{name: name, params: &params, summary: "Help not available", hasSummary: true,
				since: "Not known", hasSince: true, group: "generic"},
		})
	}
}

func (c *CLI) cliAddCommandDocArg(reply *hiredis.Reply) cliCommandArg {
	var arg cliCommandArg
	if reply.Type != hiredis.Map && reply.Type != hiredis.Array {
		return arg
	}
	for i := 0; i+1 < len(reply.Element); i += 2 {
		key := cstr(reply.Element[i].Str)
		val := reply.Element[i+1]
		switch key {
		case "name":
			arg.name = cstr(val.Str)
		case "display_text":
			arg.displayText = strp(cstr(val.Str))
		case "token":
			arg.token = strp(cstr(val.Str))
		case "type":
			switch cstr(val.Str) {
			case "string":
				arg.typ = argTypeString
			case "integer":
				arg.typ = argTypeInteger
			case "double":
				arg.typ = argTypeDouble
			case "key":
				arg.typ = argTypeKey
			case "pattern":
				arg.typ = argTypePattern
			case "unix-time":
				arg.typ = argTypeUnixTime
			case "pure-token":
				arg.typ = argTypePureToken
			case "oneof":
				arg.typ = argTypeOneof
			case "block":
				arg.typ = argTypeBlock
			}
		case "arguments":
			arg.subargs = make([]cliCommandArg, len(val.Element))
			for j, e := range val.Element {
				arg.subargs[j] = c.cliAddCommandDocArg(e)
			}
		case "flags":
			for _, f := range val.Element {
				switch cstr(f.Str) {
				case "optional":
					arg.flags |= argOptional
				case "multiple":
					arg.flags |= argMultiple
				case "multiple_token":
					arg.flags |= argMultipleToken
				}
			}
		}
	}
	return arg
}

// cliFillInCommandHelpEntry names an entry for a command or subcommand.
func cliFillInCommandHelpEntry(cmdname, subcommandname string, hasSub bool) helpEntry {
	var h helpEntry
	h.argv = []string{strings.ToUpper(cmdname)}
	if hasSub {
		sub := subcommandname
		if p := strings.IndexByte(sub, '|'); p >= 0 {
			sub = sub[p+1:]
		}
		h.argv = append(h.argv, strings.ToUpper(sub))
	}
	h.full = strings.Join(h.argv, " ")
	h.typ = helpCommand
	h.docs.name = h.full
	return h
}

// cliInitCommandHelpEntry adds entries for a COMMAND DOCS entry and its
// subcommands.
func (c *CLI) cliInitCommandHelpEntry(cmdname, subcommandname string, hasSub bool, specs *hiredis.Reply, groups map[string]bool, groupOrder *[]string) {
	idx := len(c.help)
	c.help = append(c.help, cliFillInCommandHelpEntry(cmdname, subcommandname, hasSub))
	for j := 0; j+1 < len(specs.Element); j += 2 {
		key := cstr(specs.Element[j].Str)
		val := specs.Element[j+1]
		switch key {
		case "summary":
			c.help[idx].docs.summary = cstr(val.Str)
			c.help[idx].docs.hasSummary = true
		case "since":
			c.help[idx].docs.since = cstr(val.Str)
			c.help[idx].docs.hasSince = true
		case "group":
			g := cstr(val.Str)
			c.help[idx].docs.group = g
			if !groups[g] {
				groups[g] = true
				*groupOrder = append(*groupOrder, g)
			}
		case "arguments":
			args := make([]cliCommandArg, len(val.Element))
			for k, e := range val.Element {
				args[k] = c.cliAddCommandDocArg(e)
			}
			c.help[idx].docs.args = args
			c.help[idx].docs.hasArgs = true
			p := makeHint(nil, 0, &c.help[idx].docs)
			c.help[idx].docs.params = &p
		case "subcommands":
			for i := 0; i+1 < len(val.Element); i += 2 {
				c.cliInitCommandHelpEntry(cmdname, cstr(val.Element[i].Str), true, val.Element[i+1], groups, groupOrder)
			}
		}
	}
}

// versionIsSupported is true when the server's version is at least since
// (NULL since: always).
func versionIsSupported(version string, since *string) bool {
	if since == nil {
		return true
	}
	v, s := version, *since
	for i := 0; i != 3; i++ {
		vp, sp := atoi(v), atoi(s)
		if vp > sp {
			return true
		} else if sp > vp {
			return false
		}
		vi := strings.IndexByte(v, '.')
		si := strings.IndexByte(s, '.')
		if vi < 0 || si < 0 {
			return false
		}
		v, s = v[vi+1:], s[si+1:]
	}
	return false
}

func removeUnsupportedArgs(args []cliCommandArg, version string) []cliCommandArg {
	out := args[:0]
	for _, a := range args {
		if versionIsSupported(version, a.since) {
			if a.subargs != nil {
				a.subargs = removeUnsupportedArgs(a.subargs, version)
			}
			out = append(out, a)
		}
	}
	return out
}

func (c *CLI) cliLegacyInitCommandHelpEntry(cmdname, subcommandname string, hasSub bool, command *commandDocs, groups map[string]bool, groupOrder *[]string, version *string) {
	h := cliFillInCommandHelpEntry(cmdname, subcommandname, hasSub)
	h.docs.summary = command.summary
	h.docs.hasSummary = true
	h.docs.since = command.since
	h.docs.hasSince = true
	h.docs.group = command.group
	if !groups[command.group] {
		groups[command.group] = true
		*groupOrder = append(*groupOrder, command.group)
	}
	if command.args != nil {
		h.docs.args = cloneArgs(command.args)
		h.docs.hasArgs = true
		if version != nil {
			h.docs.args = removeUnsupportedArgs(h.docs.args, *version)
		}
		p := makeHint(nil, 0, &h.docs)
		h.docs.params = &p
	}
	c.help = append(c.help, h)
	for i := range command.subcommands {
		sub := &command.subcommands[i]
		if version == nil || versionIsSupported(*version, strp(sub.since)) {
			c.cliLegacyInitCommandHelpEntry(cmdname, sub.name, true, sub, groups, groupOrder, version)
		}
	}
}

// cliGetServerVersion reads redis_version from INFO SERVER.
func (c *CLI) cliGetServerVersion() *string {
	if c.cfg.serverVersion != nil {
		return c.cfg.serverVersion
	}
	if c.ctx == nil {
		return nil
	}
	info := c.ctx.Command("INFO", "SERVER")
	if info == nil || info.Type == hiredis.Error {
		return strp("")
	}
	const key = "\nredis_version:"
	s := cstr(info.Str)
	if p := strings.Index(s, key); p >= 0 {
		rest := s[p+len(key):]
		if e := strings.IndexByte(rest, '\r'); e >= 0 {
			v := rest[:e]
			c.cfg.serverVersion = &v
			return &v
		}
	}
	return nil
}

func (c *CLI) cliInitGroupHelpEntries(groupOrder []string) {
	for _, g := range groupOrder {
		name := "@" + g
		c.help = append(c.help, helpEntry{typ: helpGroup, argv: []string{name}, full: name})
	}
}

func (c *CLI) sortHelp() {
	sort.SliceStable(c.help, func(i, j int) bool { return c.help[i].full < c.help[j].full })
}

func (c *CLI) cliLegacyInitHelp() {
	version := c.cliGetServerVersion()
	c.help = nil
	groups := map[string]bool{}
	var order []string
	for i := range legacyCommandTable {
		cmd := &legacyCommandTable[i]
		if version == nil || versionIsSupported(*version, strp(cmd.since)) {
			c.cliLegacyInitCommandHelpEntry(cmd.name, "", false, cmd, groups, &order, version)
		}
	}
	c.cliInitGroupHelpEntries(order)
	c.sortHelp()
}

// cliInitHelp fills the help table from COMMAND DOCS, or from the built-in
// table when there is no server or it does not know COMMAND DOCS.
func (c *CLI) cliInitHelp() {
	c.helpLoaded = true
	if !c.cliConnect(ccQuiet) {
		c.cliLegacyInitHelp()
		return
	}
	table := c.ctx.Command("COMMAND", "DOCS")
	if table == nil || table.Type == hiredis.Error {
		c.cliLegacyInitHelp()
		c.cliLegacyIntegrateHelp()
		return
	}
	if table.Type != hiredis.Map && table.Type != hiredis.Array {
		return
	}
	c.help = nil
	groups := map[string]bool{}
	var order []string
	for i := 0; i+1 < len(table.Element); i += 2 {
		c.cliInitCommandHelpEntry(cstr(table.Element[i].Str), "", false, table.Element[i+1], groups, &order)
	}
	c.cliInitGroupHelpEntries(order)
	c.sortHelp()
}

// cliOutputCommandHelp prints one command's help.
func (c *CLI) cliOutputCommandHelp(help *commandDocs, group bool) {
	params := "(null)"
	if help.params != nil {
		params = *help.params
	}
	c.printf("\r\n  \x1b[1m%s\x1b[0m \x1b[90m%s\x1b[0m\r\n", help.name, params)
	c.printf("  \x1b[33msummary:\x1b[0m %s\r\n", nullStr(help.summary, help.hasSummary))
	if help.hasSince {
		c.printf("  \x1b[33msince:\x1b[0m %s\r\n", help.since)
	}
	if group {
		c.printf("  \x1b[33mgroup:\x1b[0m %s\r\n", help.group)
	}
}

func nullStr(s string, ok bool) string {
	if !ok {
		return "(null)"
	}
	return s
}

// cliOutputGenericHelp is what "help" alone prints.
func (c *CLI) cliOutputGenericHelp() {
	c.printf("%s %s\n", c.name, cliVersion())
	c.stdout.WriteString(c.named(
		"To get help about Redis commands type:\n" +
			"      \"help @<group>\" to get a list of commands in <group>\n" +
			"      \"help <command>\" for help on <command>\n" +
			"      \"help <tab>\" to get a list of possible help topics\n" +
			"      \"quit\" to exit\n" +
			"\n" +
			"To set redis-cli preferences:\n" +
			"      \":set hints\" enable online hints\n" +
			"      \":set nohints\" disable online hints\n" +
			"Set your preferences in ~/.redisclirc\n"))
}

// cliOutputHelp is "help" with arguments: a command's help, or a group's.
func (c *CLI) cliOutputHelp(argv []string) {
	if len(argv) == 0 {
		c.cliOutputGenericHelp()
		return
	}
	group := ""
	isGroup := false
	if strings.HasPrefix(argv[0], "@") {
		group = cstr(argv[0][1:])
		isGroup = true
	}
	if !c.helpLoaded {
		c.cliInitHelp()
	}
	for i := range c.help {
		entry := &c.help[i]
		if entry.typ != helpCommand {
			continue
		}
		if !isGroup {
			if len(argv) <= len(entry.argv) {
				j := 0
				for ; j < len(argv); j++ {
					if !strings.EqualFold(cstr(argv[j]), entry.argv[j]) {
						break
					}
				}
				if j == len(argv) {
					c.cliOutputCommandHelp(&entry.docs, true)
				}
			}
		} else if strings.EqualFold(group, entry.docs.group) {
			c.cliOutputCommandHelp(&entry.docs, false)
		}
	}
	c.printf("\r\n")
}

// completionCallback offers command names (and, after "help ", groups).
func (c *CLI) completionCallback(buf string) []string {
	startpos := 0
	mask := helpCommand
	if len(buf) >= 5 && strings.EqualFold(buf[:5], "help ") {
		startpos = 5
		for startpos < len(buf) && sds.IsSpace(buf[startpos]) {
			startpos++
		}
		mask = helpCommand | helpGroup
	}
	var out []string
	for i := range c.help {
		if c.help[i].typ&mask == 0 {
			continue
		}
		prefix := buf[startpos:]
		full := c.help[i].full
		if len(prefix) <= len(full) && strings.EqualFold(prefix, full[:len(prefix)]) {
			out = append(out, buf[:startpos]+full)
		}
	}
	return out
}

// sdscatOrEmpty appends value, or "" for an empty one.
func sdscatOrEmpty(b []byte, value string) []byte {
	if value == "" {
		return append(b, `""`...)
	}
	return append(b, value...)
}

func addSeparator(b []byte, length *int, sep string, isLast bool) []byte {
	if len(b) > *length && !isLast {
		b = append(b, sep...)
		*length = len(b)
	}
	return b
}

func clearMatchedArgs(args []cliCommandArg) {
	for i := range args {
		args[i].matched = 0
		args[i].matchedToken = false
		args[i].matchedName = false
		args[i].matchedAll = false
		if args[i].subargs != nil {
			clearMatchedArgs(args[i].subargs)
		}
	}
}

func addHintForArguments(hint []byte, args []cliCommandArg, sep string) []byte {
	length := len(hint)
	numargs := len(args)
	for i := 0; i < numargs; i++ {
		if args[i].flags&argOptional == 0 {
			hint = addHintForArgument(hint, &args[i])
			hint = addSeparator(hint, &length, sep, i == numargs-1)
			continue
		}
		j := i
		incomplete := -1
		for ; j < numargs; j++ {
			if args[j].flags&argOptional == 0 {
				break
			}
			if args[j].matched != 0 && !args[j].matchedAll {
				hint = addHintForArgument(hint, &args[j])
				hint = addSeparator(hint, &length, sep, i == numargs-1)
				incomplete = j
			}
		}
		if j == numargs || args[j].matched == 0 {
			for ; i < j; i++ {
				if incomplete != i {
					hint = addHintForArgument(hint, &args[i])
					hint = addSeparator(hint, &length, sep, i == numargs-1)
				}
			}
		}
		i = j - 1
	}
	return hint
}

func addHintForRepeatedArgument(hint []byte, arg *cliCommandArg) []byte {
	if arg.flags&argMultiple == 0 {
		return hint
	}
	one := []cliCommandArg{*arg}
	clearMatchedArgs(one)
	*arg = one[0]
	if len(hint) > 0 && hint[0] != 0 {
		hint = append(hint, ' ')
	}
	hint = append(hint, '[')
	if arg.flags&argMultipleToken != 0 {
		hint = sdscatOrEmpty(hint, deref(arg.token))
		if arg.typ != argTypePureToken {
			hint = append(hint, ' ')
		}
	}
	switch arg.typ {
	case argTypeOneof:
		hint = addHintForArguments(hint, arg.subargs, "|")
	case argTypeBlock:
		hint = addHintForArguments(hint, arg.subargs, " ")
	case argTypePureToken:
	default:
		hint = sdscatOrEmpty(hint, displayName(arg))
	}
	return append(hint, " ...]"...)
}

func deref(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

func displayName(arg *cliCommandArg) string {
	if arg.displayText != nil {
		return *arg.displayText
	}
	return arg.name
}

func addHintForArgument(hint []byte, arg *cliCommandArg) []byte {
	if arg.matchedAll {
		return hint
	}
	if arg.flags&argOptional != 0 && arg.matched == 0 {
		hint = append(hint, '[')
	}
	if arg.token != nil && !arg.matchedToken {
		hint = sdscatOrEmpty(hint, *arg.token)
		if arg.typ != argTypePureToken {
			hint = append(hint, ' ')
		}
	}
	switch arg.typ {
	case argTypeOneof:
		if arg.matched == 0 {
			hint = addHintForArguments(hint, arg.subargs, "|")
		} else {
			for i := range arg.subargs {
				if arg.subargs[i].matched != 0 {
					hint = addHintForArgument(hint, &arg.subargs[i])
				}
			}
		}
	case argTypeBlock:
		hint = addHintForArguments(hint, arg.subargs, " ")
	case argTypePureToken:
	default:
		if !arg.matchedName {
			hint = sdscatOrEmpty(hint, displayName(arg))
		}
	}
	hint = addHintForRepeatedArgument(hint, arg)
	if arg.flags&argOptional != 0 && arg.matched == 0 {
		hint = append(hint, ']')
	}
	return hint
}

// onlyBlanks is true when sscanf would meet the end of its input before
// converting anything, and return EOF, which is not 0.
func onlyBlanks(word string) bool {
	for i := 0; i < len(word); i++ {
		if !sds.IsSpace(word[i]) {
			return false
		}
	}
	return true
}

// sscanfLld is sscanf(word, "%lld", &v) != 0: blanks, then an integer.
func sscanfLld(word string) bool {
	word = cstr(word)
	if onlyBlanks(word) {
		return true
	}
	_, used, _ := strtoll(word)
	return used > 0
}

// sscanfLf is sscanf(word, "%lf", &v) != 0.
func sscanfLf(word string) bool {
	word = cstr(word)
	if onlyBlanks(word) {
		return true
	}
	_, used := strtod(word)
	return used > 0
}

func matchNoTokenArg(words []string, arg *cliCommandArg) int {
	switch arg.typ {
	case argTypeBlock:
		arg.matched += matchArgs(words, arg.subargs)
		arg.matchedAll = true
		for i := range arg.subargs {
			if !arg.subargs[i].matchedAll {
				arg.matchedAll = false
			}
		}
	case argTypeOneof:
		for i := range arg.subargs {
			if matchArg(words, &arg.subargs[i]) != 0 {
				arg.matched += arg.subargs[i].matched
				arg.matchedAll = arg.subargs[i].matchedAll
				break
			}
		}
	case argTypeInteger, argTypeUnixTime:
		if sscanfLld(words[0]) {
			arg.matched++
			arg.matchedName = true
			arg.matchedAll = true
		} else {
			arg.matched = 0
			arg.matchedName = false
		}
	case argTypeDouble:
		if sscanfLf(words[0]) {
			arg.matched++
			arg.matchedName = true
			arg.matchedAll = true
		} else {
			arg.matched = 0
			arg.matchedName = false
		}
	default:
		arg.matched++
		arg.matchedName = true
		arg.matchedAll = true
	}
	return arg.matched
}

func matchToken(words []string, arg *cliCommandArg) bool {
	if !strings.EqualFold(*arg.token, cstr(words[0])) {
		return false
	}
	arg.matchedToken = true
	arg.matched = 1
	return true
}

func matchArgOnce(words []string, arg *cliCommandArg) int {
	if arg.token != nil {
		if !matchToken(words, arg) {
			return 0
		}
		if arg.typ == argTypePureToken {
			arg.matchedAll = true
			return 1
		}
		if len(words) == 1 {
			return 1
		}
		words = words[1:]
	}
	if matchNoTokenArg(words, arg) == 0 {
		return 0
	}
	return arg.matched
}

func matchArg(words []string, arg *cliCommandArg) int {
	matchedWords := 0
	matchedOnce := matchArgOnce(words, arg)
	if arg.flags&argMultiple == 0 {
		return matchedOnce
	}
	matchedWords += matchedOnce
	for arg.matchedAll && matchedWords < len(words) {
		one := []cliCommandArg{*arg}
		clearMatchedArgs(one)
		*arg = one[0]
		if arg.token != nil && arg.flags&argMultipleToken == 0 {
			matchedOnce = matchNoTokenArg(words[matchedWords:], arg)
			if arg.matched != 0 {
				arg.matchedToken = true
			}
		} else {
			matchedOnce = matchArgOnce(words[matchedWords:], arg)
		}
		matchedWords += matchedOnce
	}
	arg.matchedAll = false
	return matchedWords
}

func matchOneOptionalArg(words []string, args []cliCommandArg, matchedarg *int) int {
	nextword := 0
	for nextarg := 0; nextword != len(words) && nextarg != len(args); nextarg++ {
		if args[nextarg].matched != 0 {
			continue
		}
		matchedWords := matchArg(words[nextword:], &args[nextarg])
		if matchedWords != 0 {
			*matchedarg = nextarg
			return matchedWords
		}
	}
	return 0
}

func matchOptionalArgs(words []string, args []cliCommandArg) int {
	nextword := 0
	matchedarg, lastmatchedarg := -1, -1
	for nextword != len(words) {
		matchedWords := matchOneOptionalArg(words[nextword:], args, &matchedarg)
		if matchedWords == 0 {
			break
		}
		if lastmatchedarg != -1 {
			args[lastmatchedarg].matchedAll = true
		}
		lastmatchedarg = matchedarg
		nextword += matchedWords
	}
	return nextword
}

func matchArgs(words []string, args []cliCommandArg) int {
	nextword := 0
	for nextarg := 0; nextword != len(words) && nextarg != len(args); nextarg++ {
		var matchedWords int
		if args[nextarg].flags&argOptional != 0 {
			lastoptional := nextarg
			for ; lastoptional < len(args); lastoptional++ {
				if args[lastoptional].flags&argOptional == 0 {
					break
				}
			}
			matchedWords = matchOptionalArgs(words[nextword:], args[nextarg:lastoptional])
			nextarg = lastoptional - 1
		} else {
			matchedWords = matchArg(words[nextword:], &args[nextarg])
			if matchedWords == 0 {
				return 0
			}
		}
		nextword += matchedWords
	}
	return nextword
}

// makeHint is the hint for the input words after the command's cmdlen
// words: the arguments not typed yet.
func makeHint(inputargv []string, cmdlen int, docs *commandDocs) string {
	if docs.hasArgs {
		clearMatchedArgs(docs.args)
		hint := []byte{}
		matchedWords := 0
		if len(inputargv) > 0 {
			matchedWords = matchArgs(inputargv[cmdlen:], docs.args)
		}
		if matchedWords == len(inputargv)-cmdlen {
			hint = addHintForArguments(hint, docs.args, " ")
		}
		return string(hint)
	}
	if len(inputargv) <= cmdlen {
		return deref(docs.params)
	}
	return ""
}

func (c *CLI) findHelpEntry(argv []string) *helpEntry {
	var entry *helpEntry
	matchlen := 0
	for i := range c.help {
		if c.help[i].typ&helpCommand == 0 {
			continue
		}
		raw := c.help[i].argv
		if len(raw) <= len(argv) {
			j := 0
			for ; j < len(raw); j++ {
				if !strings.EqualFold(raw[j], cstr(argv[j])) {
					break
				}
			}
			if j == len(raw) && len(raw) > matchlen {
				matchlen = len(raw)
				entry = &c.help[i]
			}
		}
	}
	return entry
}

// getHintForInput is the hint for a partial input line; ok is false when
// no command matches.
func (c *CLI) getHintForInput(input string) (string, bool) {
	inputargv, ok := sds.SplitArgs(input)
	if !ok {
		inputargv = nil
	}
	endspace := len(input) > 0 && sds.IsSpace(input[len(input)-1])
	matchargc := len(inputargv)
	if !endspace {
		matchargc--
	}
	if matchargc < 0 {
		matchargc = 0
	}
	entry := c.findHelpEntry(inputargv[:min(matchargc, len(inputargv))])
	if entry == nil {
		return "", false
	}
	return makeHint(inputargv[:min(matchargc, len(inputargv))], len(entry.argv), &entry.docs), true
}

// hintsCallback is linenoise's hint for buf.
func (c *CLI) hintsCallback(buf string) (string, int, bool, bool) {
	if !c.hints {
		return "", 0, false, false
	}
	hint, ok := c.getHintForInput(buf)
	if !ok {
		return "", 0, false, false
	}
	endspace := len(buf) > 0 && sds.IsSpace(buf[len(buf)-1])
	if !endspace {
		hint = " " + hint
	}
	return hint, 90, false, true
}
