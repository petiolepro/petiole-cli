package cli

import (
	"fmt"
	"io"
	"strings"
)

// The scripts are written from completed alone: a command, a flag or a
// word in them comes from the table of commands, and the ids of the
// workflows from petiole completion --workflows, on Tab. They never ask
// the API, and run no word they complete.

// writeBash writes the script for bash 3.2 and later, the bash of macOS
// among them, without the bash-completion package. Its functions end with
// status 0 and stop no shell under set -e.
func writeBash(w io.Writer, c completed) {
	fmt.Fprintf(w, `# bash completion for petiole, written by petiole %s.
# Homebrew installs it. Otherwise, to complete petiole on Tab, add this
# line to ~/.bashrc:
#   eval "$(petiole completion bash)"

# _petiole_offer WORD...: the words that begin as the word on the cursor.
_petiole_offer() {
    local word
    for word; do
        if [[ $word == "$cur"* ]]; then
            COMPREPLY+=("$word")
        fi
    done
}

# _petiole_workflows: the ids of the workflows the key may use, as
# petiole last saw them.
_petiole_workflows() {
    local id
    while IFS= read -r id; do
        if [[ $id == "$cur"* ]]; then
            COMPREPLY+=("$id")
        fi
    done < <(petiole completion --workflows 2>/dev/null)
}

# _petiole_pads: the ids of the pads, as petiole last saw them.
_petiole_pads() {
    local id
    while IFS= read -r id; do
        if [[ $id == "$cur"* ]]; then
            COMPREPLY+=("$id")
        fi
    done < <(petiole completion --pads 2>/dev/null)
}

# _petiole_paths [-d]: the files and folders, or the folders alone.
_petiole_paths() {
    local path
    if type compopt >/dev/null 2>&1; then
        compopt -o filenames 2>/dev/null || true
    fi
    while IFS= read -r path; do
        COMPREPLY+=("$path")
    done < <(compgen "${1:--f}" -- "$cur")
}

# _petiole_given FLAG...: sets given to how many arguments the command has
# before the cursor, beside its flags and the values of FLAG....
_petiole_given() {
    local j word flag skip=
    given=0
    for ((j = 2; j < COMP_CWORD; j++)); do
        word=${COMP_WORDS[j]}
        if [[ -n $skip ]]; then
            skip=
            continue
        fi
        case $word in
        --)
            given=$((given + COMP_CWORD - j - 1))
            return 0
            ;;
        =)
            skip=1
            ;;
        -*)
            word=${word#-}
            word=${word#-}
            for flag; do
                if [[ $word == "$flag" && ${COMP_WORDS[j+1]} != = ]]; then
                    skip=1
                fi
            done
            ;;
        *)
            given=$((given + 1))
            ;;
        esac
    done
}

_petiole() {
    local cur=${COMP_WORDS[COMP_CWORD]} prev= command= given=0
    COMPREPLY=()
    ((COMP_CWORD > 1)) && prev=${COMP_WORDS[COMP_CWORD-1]}
    # bash splits --flag=value at its =.
    if [[ $cur == = ]]; then
        cur=
    elif [[ $prev == = ]] && ((COMP_CWORD > 2)); then
        prev=${COMP_WORDS[COMP_CWORD-2]}
    fi
    # A flag first is petiole alone's.
    if ((COMP_CWORD > 1)) && [[ ${COMP_WORDS[1]} != -* ]]; then
        command=${COMP_WORDS[1]}
    fi
    if ((COMP_CWORD == 1)) && [[ $cur != -* ]]; then
        _petiole_offer %s
        return 0
    fi
    case $command in
`, c.version, strings.Join(c.names(), " "))
	for _, command := range c.commands {
		if len(command.flags) == 0 && command.complete == completeNothing {
			continue
		}
		pattern := command.name
		if pattern == "" {
			pattern = "''"
		}
		fmt.Fprintf(w, "    %s)\n", pattern)
		var cases []string
		for _, f := range command.flags {
			if !f.takes() {
				continue
			}
			action := "return 0"
			if f.workflow {
				action = "_petiole_workflows; return 0"
			}
			cases = append(cases, fmt.Sprintf("        --%[1]s|-%[1]s) %s ;;\n", f.name, action))
		}
		if len(cases) > 0 {
			fmt.Fprintf(w, "        case $prev in\n%s        esac\n", strings.Join(cases, ""))
		}
		if len(command.flags) > 0 {
			var flags []string
			for _, f := range command.flags {
				flags = append(flags, "--"+f.name)
			}
			fmt.Fprintf(w, "        if [[ $cur == -* ]]; then\n            _petiole_offer %s\n            return 0\n        fi\n", strings.Join(flags, " "))
		}
		if command.complete != completeNothing {
			fmt.Fprintf(w, "        %s\n", strings.Join(append([]string{"_petiole_given"}, command.valueFlags()...), " "))
			fmt.Fprintf(w, "        ((given < %d)) || return 0\n", command.most)
			switch command.complete {
			case completePaths:
				fmt.Fprintln(w, "        _petiole_paths")
			case completeFolders:
				fmt.Fprintln(w, "        _petiole_paths -d")
			case completeWorkflows:
				fmt.Fprintln(w, "        _petiole_workflows")
			case completePads:
				fmt.Fprintln(w, "        _petiole_pads")
			default:
				fmt.Fprintf(w, "        _petiole_offer %s\n", strings.Join(c.words(command.complete), " "))
			}
		}
		fmt.Fprintln(w, "        ;;")
	}
	fmt.Fprint(w, `    esac
    return 0
}

complete -F _petiole petiole
`)
}

// writeZsh writes the script for zsh's completion system: a function for
// a folder of $fpath, as Homebrew installs it, which also registers
// itself when sourced.
func writeZsh(w io.Writer, c completed) {
	fmt.Fprintf(w, `#compdef petiole
# zsh completion for petiole, written by petiole %s.
# Homebrew installs it. Otherwise, to complete petiole on Tab, add this
# line to ~/.zshrc, after compinit:
#   source <(petiole completion zsh)

# _petiole_workflows: the ids of the workflows the key may use, as
# petiole last saw them.
_petiole_workflows() {
  local -a ids
  ids=(${(f)"$(petiole completion --workflows 2>/dev/null)"})
  _wanted workflows expl workflow compadd -a ids
}

# _petiole_pads: the ids of the pads, as petiole last saw them.
_petiole_pads() {
  local -a ids
  ids=(${(f)"$(petiole completion --pads 2>/dev/null)"})
  _wanted pads expl pad compadd -a ids
}

_petiole() {
  local curcontext=$curcontext state state_descr line ret=1
  typeset -A opt_args
  _arguments -C \
`, c.version)
	for _, f := range c.alone().flags {
		fmt.Fprintf(w, "    %s \\\n", zshFlag(f, "(1 *)"))
	}
	fmt.Fprint(w, `    '1: :->command' \
    '*:: :->argument' && ret=0
  case $state in
  command)
    local -a commands
    commands=(
`)
	for _, command := range c.named() {
		fmt.Fprintf(w, "      %s\n", zshQuote(command.name+":"+command.summary))
	}
	fmt.Fprint(w, `    )
    _describe -t commands 'petiole command' commands && ret=0
    ;;
  argument)
    curcontext=${curcontext%:*:*}:petiole-$words[1]:
    case $words[1] in
`)
	for _, command := range c.named() {
		var specs []string
		for _, f := range command.flags {
			specs = append(specs, zshFlag(f, ""))
		}
		message := map[completion]string{completePaths: "folder or photo", completeFolders: "folder", completeWorkflows: "workflow", completePads: "pad", completeCommands: "command", completeShells: "shell"}[command.complete]
		switch command.complete {
		case completePaths:
			specs = append(specs, zshQuote("1:"+message+":_files"))
		case completeFolders:
			// _files -/ falls back to every file when no folder matches.
			specs = append(specs, zshQuote("1:"+message+":_path_files -/"))
		case completeWorkflows:
			specs = append(specs, zshQuote("1:"+message+":_petiole_workflows"))
		case completePads:
			specs = append(specs, zshQuote("1:"+message+":_petiole_pads"))
		case completeCommands, completeShells:
			specs = append(specs, zshQuote("1:"+message+":("+strings.Join(c.words(command.complete), " ")+")"))
		}
		if len(specs) == 0 {
			continue
		}
		fmt.Fprintf(w, "    %s)\n      _arguments \\\n        %s && ret=0\n      ;;\n", command.name, strings.Join(specs, " \\\n        "))
	}
	fmt.Fprint(w, `    esac
    ;;
  esac
  return ret
}

if [[ $funcstack[1] == _petiole ]]; then
  _petiole "$@"
else
  compdef _petiole petiole
fi
`)
}

// zshFlag is a flag as _arguments takes it, after the flags and arguments
// it excludes.
func zshFlag(f completedFlag, excludes string) string {
	about := strings.NewReplacer(`\`, `\\`, `[`, `\[`, `]`, `\]`).Replace(f.about)
	spec := excludes + "--" + f.name
	switch {
	case f.workflow:
		spec += "=[" + about + "]:" + f.value + ":_petiole_workflows"
	case f.takes():
		spec += "=[" + about + "]:" + f.value + ": "
	default:
		spec += "[" + about + "]"
	}

	return zshQuote(spec)
}

// zshQuote quotes text for zsh, and bash, as one word.
func zshQuote(text string) string {
	return "'" + strings.ReplaceAll(text, "'", `'\''`) + "'"
}

// writeFish writes the script for fish 3 and later.
func writeFish(w io.Writer, c completed) {
	fmt.Fprintf(w, `# fish completion for petiole, written by petiole %s.
# Homebrew installs it. Otherwise, to complete petiole on Tab:
#   petiole completion fish > ~/.config/fish/completions/petiole.fish

# __petiole_none: nothing is typed after petiole yet.
function __petiole_none
    set -l words (commandline -opc)
    not set -q words[2]
end

# __petiole_alone: no command is typed, so petiole alone's flags apply.
function __petiole_alone
    set -l words (commandline -opc)
    not set -q words[2]; or string match -q -- '-*' $words[2]
end

# __petiole_using COMMAND: COMMAND is the command typed.
function __petiole_using
    set -l words (commandline -opc)
    test "$words[2]" = $argv[1]
end

# __petiole_room COMMAND MOST [FLAG...]: COMMAND is the command typed, and
# it has fewer than MOST arguments, beside its flags and the values of
# FLAG....
function __petiole_room
    set -l words (commandline -opc)
    test "$words[2]" = $argv[1]; or return 1
    set -e words[1..2]
    set -l given 0
    set -l skip 0
    set -l rest 0
    for word in $words
        if test $rest -eq 1
            set given (math $given + 1)
        else if test $skip -eq 1
            set skip 0
        else if test "$word" = --
            set rest 1
        else if string match -q -- '-*' $word
            if not string match -q -- '*=*' $word; and contains -- (string replace -r -- '^--?' '' $word) $argv[3..-1]
                set skip 1
            end
        else
            set given (math $given + 1)
        end
    end
    test $given -lt $argv[2]
end

complete -c petiole -f
`, c.version)
	for _, command := range c.named() {
		fmt.Fprintf(w, "complete -c petiole -n __petiole_none -a %s -d %s\n", command.name, fishQuote(command.summary))
	}
	for _, f := range c.alone().flags {
		fmt.Fprintln(w, fishFlag("__petiole_alone", f))
	}
	for _, command := range c.named() {
		condition := "'__petiole_using " + command.name + "'"
		for _, f := range command.flags {
			fmt.Fprintln(w, fishFlag(condition, f))
		}
		if command.complete == completeNothing {
			continue
		}
		room := fishQuote(strings.Join(append([]string{"__petiole_room", command.name, fmt.Sprint(command.most)}, command.valueFlags()...), " "))
		switch command.complete {
		case completePaths:
			fmt.Fprintf(w, "complete -c petiole -n %s -F\n", room)
		case completeFolders:
			fmt.Fprintf(w, "complete -c petiole -n %s -a '(__fish_complete_directories (commandline -ct))'\n", room)
		case completeWorkflows:
			fmt.Fprintf(w, "complete -c petiole -n %s -a '(petiole completion --workflows 2>/dev/null)'\n", room)
		case completePads:
			fmt.Fprintf(w, "complete -c petiole -n %s -a '(petiole completion --pads 2>/dev/null)'\n", room)
		default:
			fmt.Fprintf(w, "complete -c petiole -n %s -a %s\n", room, fishQuote(strings.Join(c.words(command.complete), " ")))
		}
	}
}

// fishFlag is the line that completes a flag where condition holds.
func fishFlag(condition string, f completedFlag) string {
	line := "complete -c petiole -n " + condition + " -l " + f.name
	switch {
	case f.workflow:
		line += " -x -a '(petiole completion --workflows 2>/dev/null)'"
	case f.takes():
		line += " -x"
	}

	return line + " -d " + fishQuote(f.about)
}

// fishQuote quotes text for fish as one word.
func fishQuote(text string) string {
	return "'" + strings.NewReplacer(`\`, `\\`, `'`, `\'`).Replace(text) + "'"
}

// writePowerShell writes the script for Windows PowerShell 5.1 and
// PowerShell 7: the table of commands as data, and what completes from it.
func writePowerShell(w io.Writer, c completed) {
	fmt.Fprintf(w, `# PowerShell completion for petiole, written by petiole %s.
# To complete petiole on Tab, add this line to your profile ($PROFILE):
#   petiole completion powershell | Out-String | Invoke-Expression

Register-ArgumentCompleter -Native -CommandName 'petiole', 'petiole.exe' -ScriptBlock {
    param($wordToComplete, $commandAst, $cursorPosition)

    # Each command: what it does; its flags, each with what its value is,
    # 'workflow', 'value' or '' for none, and what it does; how many
    # arguments it takes, and what they are.
    $commands = [ordered]@{
`, c.version)
	for _, command := range c.commands {
		var flags []string
		for _, f := range command.flags {
			kind := ""
			switch {
			case f.workflow:
				kind = "workflow"
			case f.takes():
				kind = "value"
			}
			flags = append(flags, fmt.Sprintf("%s = @(%s, %s)", psQuote(f.name), psQuote(kind), psQuote(f.about)))
		}
		var words []string
		for _, word := range c.words(command.complete) {
			words = append(words, psQuote(word))
		}
		arguments := map[completion]string{completePaths: "paths", completeFolders: "folders", completeWorkflows: "workflows", completePads: "pads", completeCommands: "words", completeShells: "words"}[command.complete]
		fmt.Fprintf(w, "        %s = @{\n            Summary = %s\n            Flags = [ordered]@{ %s }\n            Most = %d\n            Arguments = %s\n            Words = @(%s)\n        }\n",
			psQuote(command.name), psQuote(command.summary), strings.Join(flags, "; "), command.most, psQuote(arguments), strings.Join(words, ", "))
	}
	fmt.Fprint(w, `    }

    $results = @(& {
        $words = @($commandAst.CommandElements |
            Where-Object { $_.Extent.EndOffset -lt $cursorPosition } |
            ForEach-Object { $_.Extent.Text })
        # A flag first is petiole alone's.
        $command = ''
        if ($words.Count -gt 1 -and -not $words[1].StartsWith('-')) {
            $command = $words[1]
        }
        if ($words.Count -eq 1 -and -not $wordToComplete.StartsWith('-')) {
            foreach ($name in $commands.Keys) {
                if ($name -ne '' -and $name.StartsWith($wordToComplete)) {
                    [System.Management.Automation.CompletionResult]::new($name, $name, 'Command', $commands[$name].Summary)
                }
            }
            return
        }
        $spec = $commands[$command]
        if ($null -eq $spec) {
            return
        }

        # A flag's value: --flag=value in one word, or the word after --flag.
        $flag = $null
        $prefix = ''
        $value = $wordToComplete
        if ($wordToComplete -match '^--?([^=]+)=(.*)$') {
            $flag = $Matches[1]
            $value = $Matches[2]
            $prefix = $wordToComplete.Substring(0, $wordToComplete.Length - $value.Length)
        } elseif ($words.Count -gt 1 -and $words[-1] -match '^--?([^=]+)$') {
            $flag = $Matches[1]
        }
        if ($null -ne $flag -and $spec.Flags.Contains($flag) -and $spec.Flags[$flag][0] -ne '') {
            if ($spec.Flags[$flag][0] -eq 'workflow') {
                foreach ($id in @(petiole completion --workflows 2>$null)) {
                    if ($id.StartsWith($value)) {
                        [System.Management.Automation.CompletionResult]::new($prefix + $id, $id, 'ParameterValue', $id)
                    }
                }
            }
            return
        }

        if ($wordToComplete.StartsWith('-')) {
            foreach ($name in $spec.Flags.Keys) {
                $text = '--' + $name
                if ($text.StartsWith($wordToComplete)) {
                    [System.Management.Automation.CompletionResult]::new($text, $text, 'ParameterName', $spec.Flags[$name][1])
                }
            }
            return
        }

        # How many arguments the command has, beside its flags and their values.
        $given = 0
        $skip = $false
        $rest = $false
        for ($i = 2; $i -lt $words.Count; $i++) {
            $word = $words[$i]
            if ($rest) {
                $given++
            } elseif ($skip) {
                $skip = $false
            } elseif ($word -eq '--') {
                $rest = $true
            } elseif ($word.StartsWith('-')) {
                $name = $word -replace '^--?', ''
                if (-not $name.Contains('=') -and $spec.Flags.Contains($name) -and $spec.Flags[$name][0] -ne '') {
                    $skip = $true
                }
            } else {
                $given++
            }
        }
        if ($command -eq '' -or $given -ge $spec.Most) {
            return
        }
        switch ($spec.Arguments) {
            'paths' {
                [System.Management.Automation.CompletionCompleters]::CompleteFilename($wordToComplete)
            }
            'folders' {
                [System.Management.Automation.CompletionCompleters]::CompleteFilename($wordToComplete) |
                    Where-Object { $_.ResultType -eq 'ProviderContainer' }
            }
            'workflows' {
                foreach ($id in @(petiole completion --workflows 2>$null)) {
                    if ($id.StartsWith($wordToComplete)) {
                        [System.Management.Automation.CompletionResult]::new($id, $id, 'ParameterValue', $id)
                    }
                }
            }
            'pads' {
                foreach ($id in @(petiole completion --pads 2>$null)) {
                    if ($id.StartsWith($wordToComplete)) {
                        [System.Management.Automation.CompletionResult]::new($id, $id, 'ParameterValue', $id)
                    }
                }
            }
            'words' {
                foreach ($word in $spec.Words) {
                    if ($word.StartsWith($wordToComplete)) {
                        [System.Management.Automation.CompletionResult]::new($word, $word, 'ParameterValue', $word)
                    }
                }
            }
        }
    })
    # With no result, PowerShell offers the files; an empty word alone says
    # there is nothing to complete. Given beside a result, it would void it.
    if ($results.Count -gt 0) {
        $results
    } else {
        ''
    }
}
`)
}

// psQuote quotes text for PowerShell as one word.
func psQuote(text string) string {
	return "'" + strings.ReplaceAll(text, "'", "''") + "'"
}
