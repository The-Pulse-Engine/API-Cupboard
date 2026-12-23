package main

import (
	"fmt"
	"io"
)

const completionUsage = "usage: cupboard completion bash|zsh|powershell"

// completionCommands goes into every script. TestCompletion compares it with the usage text.
const completionCommands = "add completion doctor install-shortcut list open remove rename run serve"

// Each script completes the command, then a shelf name after remove and rename.
// cupboard list --json never reads the keychain, so Tab cannot open a password dialog.
var completionScripts = map[string]string{
	"bash": `# cupboard completion for bash
_cupboard() {
  local cur=${COMP_WORDS[COMP_CWORD]} words=
  if [ "$COMP_CWORD" -eq 1 ]; then
    words="` + completionCommands + `"
  elif [ "$COMP_CWORD" -eq 2 ]; then
    case ${COMP_WORDS[1]} in
      remove|rename) words=$(cupboard list --json 2>/dev/null | sed -n 's/^    "name": "\([a-z0-9-]*\)",.*/\1/p') ;;
      completion) words="bash zsh powershell" ;;
    esac
  fi
  COMPREPLY=($(compgen -W "$words" -- "$cur"))
}
complete -o default -F _cupboard cupboard cupboard.exe
`,
	"zsh": `#compdef cupboard
# cupboard completion for zsh
_cupboard() {
  local -a words_found
  if (( CURRENT == 2 )); then
    words_found=(` + completionCommands + `)
  elif (( CURRENT == 3 )); then
    case $words[2] in
      remove|rename) words_found=(${(f)"$(cupboard list --json 2>/dev/null | sed -n 's/^    "name": "\([a-z0-9-]*\)",.*/\1/p')"}) ;;
      completion) words_found=(bash zsh powershell) ;;
    esac
  fi
  if (( $#words_found )); then
    compadd -a words_found
  else
    _files
  fi
}
compdef _cupboard cupboard
`,
	"powershell": `# cupboard completion for PowerShell
Register-ArgumentCompleter -Native -CommandName cupboard, cupboard.exe -ScriptBlock {
  param($word, $ast, $cursor)
  $typed = @($ast.CommandElements | Where-Object { $_.Extent.EndOffset -lt $cursor } | ForEach-Object { "$_" })
  $found = @()
  if ($typed.Count -eq 1) {
    $found = '` + completionCommands + `' -split ' '
  } elseif ($typed.Count -eq 2) {
    switch ($typed[1]) {
      { $_ -in 'remove', 'rename' } { $found = (cupboard list --json 2>$null | Out-String | ConvertFrom-Json) | ForEach-Object { $_.name } }
      'completion' { $found = 'bash', 'zsh', 'powershell' }
    }
  }
  $found | Where-Object { $_ -and $_.StartsWith($word) } | ForEach-Object {
    [System.Management.Automation.CompletionResult]::new($_, $_, 'ParameterValue', $_)
  }
}
`,
}

func cmdCompletion(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	if len(args) == 1 && (args[0] == "-h" || args[0] == "--help") {
		fmt.Fprintln(stderr, completionUsage)
		return 0
	}
	if len(args) == 1 {
		if script, ok := completionScripts[args[0]]; ok {
			fmt.Fprint(stdout, script)
			return 0
		}
	}
	fmt.Fprintln(stderr, completionUsage)
	return 2
}
