-- Red Citadel OMP Tern host block: talks to native Rust `dmb persistent manager-api`
-- over stdin/stdout JSON for bots, shared project spaces, approval queue, and replay telemetry.

local ui = require("./manager-ui")
local HOME = tern.getenv("HOME") or tern.getenv("USERPROFILE") or ""
local DMB_BIN = tern.getenv("DMB_BIN") or (HOME .. "/.deepmodebot/bin/dmb")

local function call_api(s, cx, req, on_done)
	s.busy = "Contacting dmb persistent manager-api..."
	s.error = nil
	cx:render()
	local ok, err = pcall(tern.process.run, { DMB_BIN, "persistent", "manager-api" }, {
		stdin = tern.json.encode(req),
		timeout_ms = 15000,
	}, function(res)
		s.busy = nil
		local decoded, payload = pcall(tern.json.decode, res.stdout or "")
		if not decoded or type(payload) ~= "table" then
			s.error = if res.timed_out
				then "Host timed out contacting dmb persistent manager-api."
				else "Invalid JSON from dmb persistent manager-api."
		elseif payload.error then
			s.error = tostring(payload.error)
		else
			on_done(payload)
		end
		cx:render()
	end)
	if not ok then
		s.busy = nil
		s.error = tostring(err)
		cx:render()
	end
end

local function refresh_home(s, cx)
	call_api(s, cx, { op = "list" }, function(data)
		s.data = data
		s.page = "home"
	end)
end

local function refresh_spaces(s, cx)
	call_api(s, cx, { op = "spaces" }, function(data)
		s.spaces = data.spaces or {}
		s.page = "spaces"
	end)
end

local function handle_action(s, act, value, cx)
	s.notice = nil
	s.error = nil
	if act == "refresh" or act == "home" then
		refresh_home(s, cx)
	elseif act == "initCitadel" then
		call_api(s, cx, { op = "init-citadel" }, function(res)
			s.notice = "Red Citadel OMP initialized (" .. tostring(#(res.bots or {})) .. " bots in space " .. tostring(res.space or "red-citadel") .. ")."
			refresh_home(s, cx)
		end)
	elseif act == "launchBot" and value then
		cx:open("deepmodebot-citadel://launch/" .. value, { window = s.window })
	elseif act == "archiveBot" and value then
		call_api(s, cx, { op = "archive", id = value }, function()
			s.notice = "Archived bot " .. value .. "."
			refresh_home(s, cx)
		end)
	elseif act == "restoreBot" and value then
		call_api(s, cx, { op = "restore", id = value }, function()
			s.notice = "Restored bot " .. value .. "."
			refresh_home(s, cx)
		end)
	elseif act == "spaces" then
		refresh_spaces(s, cx)
	elseif act == "approveItem" and value then
		call_api(s, cx, { op = "review", id = value, decision = "approve" }, function()
			s.notice = "Approved shared finding " .. value .. "."
			refresh_spaces(s, cx)
		end)
	elseif act == "rejectItem" and value then
		call_api(s, cx, { op = "review", id = value, decision = "reject" }, function()
			s.notice = "Rejected shared finding " .. value .. "."
			refresh_spaces(s, cx)
		end)
	elseif act == "retractItem" and value then
		call_api(s, cx, { op = "review", id = value, decision = "retract" }, function()
			s.notice = "Retracted shared finding " .. value .. "."
			refresh_spaces(s, cx)
		end)
	elseif act == "telemetry" then
		s.page = "telemetry"
		cx:render()
	elseif act == "runReplay" and s.replayPath and s.replayPath ~= "" then
		call_api(s, cx, { op = "replay", sessionFile = s.replayPath }, function(res)
			s.replayReport = res.report
			s.page = "telemetry"
		end)
	end
end

tern.block.define("manager", {
	font = "sans",
	features = { "edit" },
	init = function(cx)
		local s = {
			page = "home",
			data = { enabled = false, citadelName = "Red Citadel", bots = {}, templates = {}, spaces = {} },
			spaces = {},
			replayPath = "",
			replayReport = nil,
		}
		refresh_home(s, cx)
		return s
	end,
	save = function()
		return { initialized = true }
	end,
	view = function(s, cx)
		return ui.render(s, cx)
	end,
	event = function(s, ev, cx)
		if s.busy then
			return
		end
		s.window = ev.window
		if ev.ev == "action" then
			handle_action(s, ev.act, ev.value, cx)
		elseif ev.ev == "edit" and ev.id == "replay.path" then
			s.replayPath = ev.text or ""
		end
	end,
})
