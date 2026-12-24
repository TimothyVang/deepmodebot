-- Red Citadel OMP Tern UI renderer for bots, shared project spaces, approval queue, and token replay telemetry.

local M = {}

local function badge(text, tone)
	return { kind = "badge", text = text, tone = tone or "muted" }
end

local function button(label, act, value, tone)
	return { kind = "button", label = label, act = act, value = value, tone = tone or "default" }
end

local function render_header(s)
	local title = (s.data and s.data.citadelName) or "Red Citadel OMP"
	local status = if s.data and s.data.enabled then badge("ENABLED", "success") else badge("OFF", "warning")
	return {
		kind = "row",
		gap = 8,
		children = {
			{ kind = "heading", text = title .. " — Persistent Mode" },
			status,
			button("Bots", "home"),
			button("Spaces & Review", "spaces"),
			button("Token Telemetry", "telemetry"),
			button("Refresh", "refresh"),
		},
	}
end

local function render_home(s)
	local rows = {}
	local bots = (s.data and s.data.bots) or {}
	if #bots == 0 then
		table.insert(rows, {
			kind = "card",
			children = {
				{ kind = "text", text = "No persistent Red Citadel bots initialized yet." },
				button("Initialize Red Citadel Squad (5 bots + approval space)", "initCitadel", nil, "accent"),
			},
		})
	else
		for _, b in bots do
			local actions = {
				button("Launch OMP", "launchBot", b.id, "accent"),
			}
			if b.archived then
				table.insert(actions, button("Restore", "restoreBot", b.id))
			else
				table.insert(actions, button("Archive", "archiveBot", b.id))
			end
			table.insert(rows, {
				kind = "card",
				children = {
					{
						kind = "row",
						gap = 8,
						children = {
							{ kind = "heading", level = 3, text = b.name .. " (" .. b.id .. ")" },
							badge(b.preset or "autonomous", "info"),
							badge(b.defaultSpace or "unassigned", "muted"),
						},
					},
					{ kind = "text", text = b.role or "" },
					{ kind = "row", gap = 6, children = actions },
				},
			})
		end
	end
	return { kind = "column", gap = 10, children = rows }
end

local function render_spaces(s)
	local rows = {}
	for _, entry in (s.spaces or {}) do
		local sp = entry.space or {}
		local items_ui = {}
		for _, item in (entry.items or {}) do
			local item_actions = {}
			if item.status == "pending" then
				table.insert(item_actions, button("Approve", "approveItem", item.id, "success"))
				table.insert(item_actions, button("Reject", "rejectItem", item.id, "danger"))
			elseif item.status == "published" then
				table.insert(item_actions, button("Retract", "retractItem", item.id, "warning"))
			end
			table.insert(items_ui, {
				kind = "card",
				children = {
					{
						kind = "row",
						gap = 6,
						children = {
							badge(item.status or "pending", if item.status == "published" then "success" else "warning"),
							badge(item.agent or "bot", "info"),
							badge(item.kind or "finding", "muted"),
							{ kind = "text", text = "share:" .. tostring(item.id) },
						},
					},
					{ kind = "text", text = item.text or "" },
					{ kind = "row", gap = 6, children = item_actions },
				},
			})
		end
		table.insert(rows, {
			kind = "card",
			children = {
				{
					kind = "row",
					gap = 8,
					children = {
						{ kind = "heading", level = 3, text = (sp.name or sp.id or "Space") .. " (" .. tostring(sp.id) .. ")" },
						badge("mode: " .. tostring(sp.mode or "curated"), "info"),
						badge("pending: " .. tostring(entry.pending or 0), "warning"),
						badge("published: " .. tostring(entry.published or 0), "success"),
					},
				},
				{ kind = "column", gap = 6, children = items_ui },
			},
		})
	end
	if #rows == 0 then
		table.insert(rows, { kind = "text", text = "No shared project spaces found. Initialize Red Citadel first." })
	end
	return { kind = "column", gap = 10, children = rows }
end

local function render_telemetry(s)
	local children = {
		{ kind = "text", text = "Replay any saved OMP session JSONL to compare Baseline vs Persistent Context Engine prompt-cache cost:" },
		{ kind = "input", id = "replay.path", value = s.replayPath or "", placeholder = "/path/to/session.jsonl" },
		button("Run Prompt-Cache Replay", "runReplay", nil, "accent"),
	}
	if s.replayReport then
		local r = s.replayReport
		table.insert(children, {
			kind = "card",
			children = {
				{ kind = "heading", level = 3, text = "Replay Result (" .. tostring(r.requests) .. " requests)" },
				{ kind = "text", text = string.format("Baseline: $%.2f | max_ctx=%d | final_ctx=%d", r.baseline.costUsd, r.baseline.maxContext, r.baseline.finalContext) },
				{ kind = "text", text = string.format("Engine  : $%.2f (-%.1f%%) | max_ctx=%d (-%.1f%%) | cuts=%d", r.engine.costUsd, r.costSavingsPct, r.engine.maxContext, r.maxContextReductionPct, r.engine.cuts) },
			},
		})
	end
	return { kind = "column", gap = 8, children = children }
end

function M.render(s, _cx)
	local body = { render_header(s) }
	if s.busy then
		table.insert(body, { kind = "banner", tone = "info", text = s.busy })
	end
	if s.error then
		table.insert(body, { kind = "banner", tone = "danger", text = s.error })
	end
	if s.notice then
		table.insert(body, { kind = "banner", tone = "success", text = s.notice })
	end
	if s.page == "spaces" then
		table.insert(body, render_spaces(s))
	elseif s.page == "telemetry" then
		table.insert(body, render_telemetry(s))
	else
		table.insert(body, render_home(s))
	end
	return { kind = "column", id = "main.wrap", gap = 12, padding = 12, children = body }
end

return M
