package harness

import (
	"fmt"

	"github.com/atqamz/hand/internal/state"
)

const CommandCodeWindows = "unsupported on Windows: commandcode is a node script, so npm leaves only .cmd shims there, which Hand does not start, and `cmd` is cmd.exe"

type commandCodeExit struct{ kind, detail string }

var commandCodeExits = map[int]commandCodeExit{
	1:   {"quiet", "exited with code 1"},
	3:   {"blocked", "not authenticated (code 3); run `commandcode login`"},
	4:   {"blocked", "permission denied (code 4)"},
	5:   {"limited", "rate limited (code 5)"},
	6:   {"quiet", "exited with code 6: network error"},
	7:   {"quiet", "exited with code 7: server error"},
	8:   {"quiet", "stopped at its max-turns cap (code 8)"},
	9:   {"quiet", "no response (code 9)"},
	10:  {"limited", state.Refused + "insufficient credits (code 10)"},
	130: {"quiet", "interrupted (code 130)"},
}

func CommandCodeExit(code int) (kind, detail string, ok bool) {
	e, ok := commandCodeExits[code]
	return e.kind, e.detail, ok
}

func commandCodeArgv(bin string, s Spec) []string {
	argv := []string{bin, "--yolo", "-t", "--skip-onboarding", "--no-auto-update", "--safe-mode"}
	if s.Model != "" {
		argv = append(argv, "-m", s.Model)
	}
	if s.Effort != "" {
		argv = append(argv, "--effort", s.Effort)
	}
	return argv
}

func CommandCodePrintArgv(bin string, s Spec, prompt string, maxTurns int) ([]string, error) {
	if err := CheckPrompt("commandcode", prompt); err != nil {
		return nil, err
	}
	if maxTurns < 1 {
		return nil, fmt.Errorf("%w: commandcode --max-turns is %d; give 1 or more", state.ErrInvalid, maxTurns)
	}
	argv := append(commandCodeArgv(bin, s), "-p", "--output-format", "json", "--max-turns", fmt.Sprint(maxTurns))
	return append(argv, prompt), nil
}
