# 21 — Tools model and loader

**Project:** `Harness.Recipes`

## Purpose

Turn `tools/tools.yaml` into a catalog of tool specs, refusing any declaration that would let an
argument value become a program.

## Depends on

- `MappingReader`, `Loaded<T>`, `Problem`, `Loc` ([20-recipe-model.md](20-recipe-model.md))
- `RootedPath`, `IFileReader` ([13-layout.md](13-layout.md))

## Provides

```
ToolLoader.Load(string root, IFileReader fs)  -> Loaded<ToolCatalog>
ToolLoader.ParseArgvToken(string text)        -> Result<ArgvToken>

record ToolCatalog(IReadOnlyList<ToolSpec> All, TimeSpan DefaultTimeout,
                   IReadOnlyList<string> EnvAllow, IReadOnlyList<Interpreter> Interpreters)
        ToolSpec?    Find(string name)
        Interpreter? InterpreterFor(string extension)
        static DefaultInterpreters        // .ps1, .py, .sh (11-format-tools.md)

record ToolSpec(string Name, string Description, Loc Loc,
                Launch Launch, IReadOnlyList<ArgSpec> Args,
                bool ReadsStdin, ToolOutput Output, TimeSpan Timeout,
                ToolEncoding Encoding = Utf8)
        ArgSpec? FindArg(string name)

enum ToolOutput   { Text, Json }
enum ToolEncoding { Utf8, Utf16 }        // how the program writes stdout (11-format-tools.md)

abstract record Launch
record CommandLaunch(IReadOnlyList<ArgvToken> Argv)            : Launch
record ScriptLaunch (RootedPath Script, Interpreter Interpreter) : Launch

record Interpreter(string Extension, IReadOnlyList<string> Command, ArgStyle Style, Loc Loc)
enum   ArgStyle { PowerShell, Gnu }          // -name:value | --name=value

record ArgvToken(IReadOnlyList<TokenPart> Parts)                 // "-Path:{path}" = 2 parts
abstract record TokenPart
record LiteralPart(string Text)      : TokenPart
record PlaceholderPart(string Name)  : TokenPart

record ArgSpec(string Name, string Description, ArgKind Kind,
               IReadOnlyList<string>? Enum, string? Pattern,
               bool Required, string? Default, Loc Loc)
        bool MustSupply => Required && Default is null
enum   ArgKind { Text, WholeNumber, TrueFalse }       // type: string | integer | boolean

static class ArgRules                                  // the value rules, used at load and at run time
    string? Check(ArgSpec spec, string value)          // null when acceptable
    bool    Matches(string pattern, string value)      // JSON Schema anchors: `$` is the very end
```

## Pseudocode

```
ToolLoader.Parse(text, root, fs):
    doc  = YamlSource.Parse(text)          // same rules as recipes: no anchors, tags, or duplicates
    m    = MappingReader(doc.Root, ...)

    defaultTimeout = m.OptionalDuration("timeout", max: 30m) ?? 60s
    envAllow       = env_allow entries: variable names, HARNESS_* refused
    interpreters   = DefaultInterpreters, with each `interpreters:` entry replacing or adding one
    tools          = each of m.OptionalSequence("tools") through ParseTool; missing => problem
                     (an empty list is fine: tools: [])
    m.RejectUnknownKeys(["timeout", "env_allow", "interpreters", "tools"])

    a second tool with the same name => problem on it
    return Loaded(...)

ParseInterpreter(extension, entry):
    extension like ".ps1"                       else problem
    .cmd / .bat                                  => problem (cmd.exe re-parses arguments)
    command: non-empty list; args: powershell | gnu
    a placeholder in command                     => problem (arguments are passed by name)
    Refusals.InterpreterProblem(command, style)  => problem

ParseTool(node, defaultTimeout, interpreters):
    t = MappingReader(node)
    name        = t.RequiredName("name")
    description = t.RequiredText("description")
    args        = t.OptionalMapping("args") through ParseArgs ?? []     // order kept
    readsStdin  = t.OptionalBool("stdin") ?? false
    output      = t.OptionalEnum("output", text|json) ?? Text
    encoding    = t.OptionalEnum("encoding", utf-8|utf8|utf-16|utf16) ?? Utf8
    timeout     = t.OptionalDuration("timeout", max: 30m) ?? defaultTimeout

    exactly one of "command" / "script", else problem
    command => tokens = each through ParseArgvToken; empty => problem
               Refusals.CommandProblems(launch, args) => a problem each
               Refusals.OptionWarnings(launch, args)  => a warning each
    script  => path = RootedPath (refused when it leaves the root)
               .cmd / .bat => problem "cmd.exe re-parses arguments, so no argument form is safe"
               no interpreter for the extension => problem "no interpreter for '.x' scripts; add one
                   under interpreters: or use command"
               file missing => problem "script not found: tools/x.ps1"
               PowerShell style => PowerShellWarnings(script)
    t.RejectUnknownKeys(["name", "description", "script", "command", "args", "stdin", "output",
                         "encoding", "timeout"])

ParseArgs(mapping):
    for each (argName, specNode):              // argName: [a-z0-9_]+
        s = MappingReader(specNode)
        description = s.RequiredText("description")
        kind     = s.OptionalEnum("type", string|integer|boolean) ?? Text
        enumVals = s.OptionalSequence("enum") as text      // never implicit-typed; empty => problem
        pattern  = s.OptionalText("pattern")               // must compile, else problem
        default  = s.OptionalText("default")
        required = s.OptionalBool("required") ?? (default is null)
        pattern with a type other than string              => problem
        an enum value that does not fit the type           => problem
        a default that fails its own type / enum / pattern => problem
        an empty default                                   => problem (empty values are never passed)
        s.RejectUnknownKeys(["description", "type", "enum", "pattern", "required", "default"])

ParseArgvToken(text):
    split into parts: "{name}" => PlaceholderPart(name); anything else => LiteralPart
    "{{" and "}}" are literal braces
    a "{" that does not start a valid placeholder, or a lone "}" => problem
```

### Refusals

```
Refusals.CommandProblems(launch, args):
    argv[0] has a placeholder     => "the program is chosen by a value"
    argv[0] is a .cmd/.bat name   => "cmd.exe re-parses its arguments, so no value is safe"
    any placeholder and IsInlineCodeRunner(argv)
        => "`{argv[0]}` could run a value as code or as a program. Give the capability its own
            script with the value as a named argument."
    a placeholder not declared in args       => "placeholder {x} is not declared under args"
    a declared arg no placeholder uses       => "arg 'x' is declared but the command never uses it"

IsInlineCodeRunner(argv):
    program = lowercase base name of argv[0], without .exe
    cmd, or a .cmd/.bat name   -> any placeholder
    a launcher                 -> any placeholder
        (env xargs sudo doas runas nohup time timeout nice start call exec ssh wsl psexec
         schtasks at rundll32 regsvr32 forfiles)
    powershell / pwsh          -> PowerShellRunsValues (below)
    a known interpreter        -> walk the tokens after argv[0], up to the first literal that is
                                  not an option (the script):
        a placeholder there                 -> true (the value could be a flag or the script)
        a code flag, in any attached form   -> true
    anything else              -> false

    code flags, per interpreter (single-dash clusters count: -ec, -pe, -le):
        bash, sh, zsh, dash, ksh   c   (bash also --rcfile, --init-file)
        fish                       c C, --command, --init-command
        python, python3, pythonw, py   c m, and -X...
        node                       e p r c i, --eval --print --require --import --loader
        deno, bun                  as node, and `eval`
        perl                       e E m M I, and -x...
        ruby                       e E r I
        php                        r B R F E d z
        lua                        e l
        rscript                    e, --expr
        cscript, wscript           any //option
        mshta                      anything

PowerShellRunsValues(argv):
    any token that is a prefix of -Command or -EncodedCommand (from -c, -e), or -ec, -cwa,
        -CommandWithArgs                                              -> true
    otherwise walk from argv[1]:
        a placeholder                                                 -> true
        -File (or a prefix of it: -f, -fi)  -> true only when no literal script path follows
        -NoProfile -NonInteractive -NoLogo -Sta -Mta                  -> continue
        -ExecutionPolicy|-ep|-ex, -WindowStyle, then a literal value  -> continue
        anything else                                                 -> true
```

Measured on Windows PowerShell 5.1: `-c`, `-co`, `-com`, `-Comm`, `-e`, `-en`, `-ec`, `-enc` all run
the next token as code; `-f`, `-fi`, `-fil` mean `-File`; a bare first token runs as a command; and
an unrecognized leading switch drops PowerShell into command mode. Hence an allowlist before
`-File`, not a list of forbidden flags.

```
Refusals.InterpreterProblem(command, style):
    cmd, or a .cmd/.bat program       => "cmd.exe re-parses its arguments"
    a launcher                        => "{program} runs whatever follows it as a program"
    powershell / pwsh:
        last token is not -File       => "a PowerShell interpreter must end with -File"
        anything but the allowlist before -File => problem
    other programs: IsInlineCodeRunner(command + [script, {value}]) => "the command runs inline code"
    style powershell for anything but powershell / pwsh => "args: powershell is for powershell or pwsh"
```

### Warnings

```
Refusals.OptionWarnings(launch, args):
    after argv[0], for each token that STARTS with a placeholder, unless a literal "--" came earlier:
        the arg has an enum, or a pattern that starts with "^" and not "^-"   -> fine
        otherwise -> "{x} could be read as an option if its value starts with '-'; put a literal
                      "--" before it, or give the argument a pattern that starts with ^"

PowerShellWarnings(script):      // measured on 5.1; see 11-format-tools.md
    no "OutputEncoding" in the script                  -> warn (output arrives garbled)
    a stdin tool with no "InputEncoding"               -> warn
    a stdin tool that uses $input                      -> warn (decoded before the script runs)
    a [bool] parameter                                 -> warn (cannot be set through -File)
```

## Errors

```
tools/tools.yaml:31: tool 'run_any': `bash` could run a value as code or as a program. Give the
  capability its own script with the value as a named argument.
tools/tools.yaml:40: tool 'x': placeholder {dir} is not declared under args
```

## Trace

None.

## Tests

- The file in [11-format-tools.md](11-format-tools.md) loads with no problems.
- Each refusal fires on its example and names the tool and line; values after the script are
  allowed (`python tools/x.py "{x}"`), values in an interpreter's option position are not.
- `{{literal}}` survives as `{literal}`; `"-Path:{path}"` becomes two parts.
- `enum: [no, yes]` stays text; an integer enum with a non-integer value is refused.
- A default that fails its own enum is refused.
- `.cmd`, `.bat`, and an unknown extension are refused in `script` form.
- The option warning fires on `[git, log, "{x}"]` and not on `[git, log, --, "{x}"]`.
