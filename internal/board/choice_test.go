package board_test

import (
	"testing"
)

func TestTheChoiceListIsDrivenFromTheKeyboardAndKeepsItsState(t *testing.T) {
	js := asset(t, "app.js")
	contains(t, "app.js", js,
		`at.closest("form[data-choose]") ?? at.closest("details.wait[open]")?.querySelector("form[data-choose]")`, `regions.size === 0 ? document.querySelector("form[data-choose]")`,
		`e.key === "Enter" && e.target instanceof HTMLInputElement && e.target.name === "choice"`, "if (!e.repeat) form.requestSubmit();",
		`.querySelector(".option-key").textContent.toLowerCase() === e.key.toLowerCase()`, "radio.checked = true;", "radio.focus();",
		`if (radio.hasAttribute("data-other")) form.querySelector("textarea[name=answer]").focus();`,
		`e.detail > 0 && e.target instanceof HTMLInputElement && e.target.hasAttribute("data-other")`,
		`addEventListener("pageshow", () => {`, `const fields = "textarea, select, input:not([type=hidden]):not([type=radio])";`, `input[type=radio]:checked`, `if (picked.has(`, `otherwise(f);`,
		`(form.action.endsWith("/keys") || form.action.endsWith("/answer")) && form.closest("details.wait")?.id`, `data.get("choice")?.split(".")[0] || "answer"`,
		`complain(form, "Pick an option or write an answer.");`, `if (res.status === 409 && form.matches(".answer") && !posting) {`, `.querySelector(".answered-block")`, "form.replaceWith(next);", `document.querySelector(".thread-head .status")?.replaceWith(status);`, "local(next);",
		`const out = form.matches(".answer") && form.querySelector(".form-error");`)
	lacks(t, "app.js", js, "data-fill", "button[data-fill]")
}

func TestTheChoiceListRows(t *testing.T) {
	css := asset(t, "board.css")
	contains(t, "rows", css,
		".options{display:grid;min-width:0;margin:0;padding:0;border:1px solid var(--line);border-radius:var(--r-lg);",
		".option{position:relative;display:grid;grid-template-columns:24px minmax(0,1fr);column-gap:var(--space-12);align-items:start;min-height:var(--row-lg);padding:var(--space-12) var(--space-14)}",
		".option+.option{padding-top:11px;border-top:1px solid var(--line)}",
		".option-key{display:grid;place-items:center;width:24px;height:24px;border:1px solid var(--line-strong);border-radius:50%;",
		".option-head{display:flex;flex-wrap:wrap;align-items:flex-start;gap:var(--space-4) var(--space-12)}", ".option-head>.badge{flex:none;margin-top:1px}",
		".option-label{flex:1 1 auto;min-width:0;color:var(--fg);font-size:14px;font-weight:600;line-height:22px;overflow-wrap:anywhere}", ".option.long .option-label{font-weight:400}",
		".option-note{color:var(--muted);font-size:14px;line-height:20px;overflow-wrap:anywhere}",
		".option:has(input:checked) .option-key,.options.done .picked .option-key{border-color:var(--accent);background:var(--accent);color:var(--bg)}",
		".option:has(input:focus-visible){outline:2px solid var(--accent);outline-offset:-2px}",
		".badge[data-tone=accent]{--tone:var(--accent);--tone-bg:var(--accent-bg)}",
		".answer[data-choose] textarea{min-height:var(--control);padding-block:5px;resize:none}",
		"@supports (text-box:trim-both cap alphabetic){.option-key{display:block;line-height:18px;text-align:center;text-box:trim-both cap alphabetic;padding-block:calc((var(--space-24) - var(--space-2) - 1cap)/2)}}",
		"@media (pointer:coarse){.option{min-height:var(--sheet);padding-block:var(--space-14)}.option+.option{padding-top:13px}")
	lacks(t, "chips", css, ".chips", ".chip{", "data-fill", ".keys-hint")
}
