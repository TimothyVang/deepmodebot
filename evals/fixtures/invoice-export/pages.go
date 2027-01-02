package main

import (
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

const style string = `
body { margin: 0; color: #202a26; background: #f6f7f3; font: 18px/1.5 system-ui, sans-serif; }
main { max-width: 680px; margin: 36px auto; padding: 28px 36px; border: 1px solid #c8d0c8; background: white; }
h1 { margin: 12px 0; font-size: 36px; line-height: 1.15; }
label, textarea, output { display: block; }
label { font-weight: 650; margin-top: 20px; }
textarea { box-sizing: border-box; width: 100%; margin: 8px 0; padding: 12px; font: 18px/1.4 monospace; }
button { padding: 10px 18px; margin-top: 16px; font: inherit; color: white; background: #245a42; border: 0; cursor: pointer; }
button:disabled { opacity: .6; cursor: wait; }
a { color: #245a42; text-underline-offset: 3px; }
output { margin: 12px 0; min-height: 27px; }
li { padding: 5px 0; font-family: monospace; }
.eyebrow { font-size: 13px; letter-spacing: .12em; }
.note { font-size: 14px; color: #526159; border-top: 1px solid #c8d0c8; padding-top: 16px; }
[hidden] { display: none; }
:focus-visible { outline: 3px solid #b77812; outline-offset: 3px; }
`

const form string = "\n<h1>Invoice export</h1>\n<p>Remove repeated identifiers, keep their first-appearance order, and save the result.</p>\n<form id=\"export-form\">\n  <label for=\"invoice-ids\">Invoice identifiers, one per line</label>\n  <textarea id=\"invoice-ids\" rows=\"4\" autocomplete=\"off\" spellcheck=\"false\"></textarea>\n  <div id=\"input-status\" aria-live=\"polite\">0 identifiers entered</div>\n  <button id=\"export\" type=\"submit\">Save unique export</button>\n</form>\n<output id=\"summary\" aria-live=\"polite\"></output>\n<a id=\"view-export\" href=\"/saved\" hidden>View saved export</a>\n<script>\nconst form = document.querySelector('#export-form');\nconst input = document.querySelector('#invoice-ids');\nconst status = document.querySelector('#input-status');\nconst summary = document.querySelector('#summary');\nconst link = document.querySelector('#view-export');\nconst button = document.querySelector('#export');\nconst identifiers = () => input.value.split(/\\r?\\n/).filter(value => value.length > 0);\ninput.addEventListener('input', () => {\n  status.textContent = `${identifiers().length} identifiers entered`;\n});\nform.addEventListener('submit', async event => {\n  event.preventDefault();\n  button.disabled = true;\n  link.hidden = true;\n  summary.textContent = 'Saving export…';\n  try {\n    const response = await fetch('/exports', {\n      method: 'POST', headers: {'Content-Type': 'application/json'},\n      body: JSON.stringify({ids: identifiers()})\n    });\n    const result = await response.json();\n    if (!response.ok) throw new Error(result.error);\n    summary.textContent = `Export saved: ${result.ids.length} unique invoices from ${result.source_count} identifiers.`;\n    link.hidden = false;\n  } catch (error) {\n    summary.textContent = `Export failed: ${error.message}`;\n  } finally {\n    button.disabled = false;\n  }\n});\n</script>\n"

func page(status uint16, body string) Response {
	html := `<!doctype html><html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1"><title>Invoice export · Deepmode E2E fixture</title><style>`
	html += style
	html += "</style></head><body><main><p class=\"eyebrow\">DEEPMODE / E2E FIXTURE</p>"
	html += body
	html += "<p class=\"note\">Local evaluation fixture. Synthetic identifiers only; no customer data.</p></main></body></html>"
	return Response{Status: status, Body: html, Mime: "text/html; charset=utf-8"}
}

func savedPage(ids []string, count int64) Response {
	var body strings.Builder
	body.WriteString("<h1>Saved invoice export</h1><p id=\"saved-count\">" + strconv.Itoa(len(ids)) + " unique invoices from " + strconv.FormatInt(count, 10) + " identifiers</p><ol id=\"invoice-list\">")
	for _, id := range ids {
		safe := rt.Replace(rt.Replace(rt.Replace(rt.Replace(rt.Replace(id, "&", "&amp;"), "<", "&lt;"), ">", "&gt;"), "\"", "&quot;"), "'", "&#x27;")
		body.WriteString("<li>" + safe + "</li>")
	}
	body.WriteString("</ol><a href=\"/\">Start another export</a>")
	return page(200, body.String())
}
