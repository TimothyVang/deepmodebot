-- Red Citadel OMP Tern window plugin: toolbar buttons, palette commands, and shortcuts
-- for every persistent bot configured in .deepmodebot/persistent.json or ~/.deepmodebot/persistent.json.

local HOME = tern.getenv("HOME") or tern.getenv("USERPROFILE") or ""
local CONFIG_PATH = tern.getenv("DMB_PERSISTENT_CONFIG") or (HOME .. "/.deepmodebot/persistent.json")
local DMB_BIN = tern.getenv("DMB_BIN") or (HOME .. "/.deepmodebot/bin/dmb")
local LAUNCH_GRACE_S = 20

type BotEntry = {
	id: string,
	name: string,
	role: string,
	keys: { string }?,
	icon: string?,
}

local function read_config(): any
	local okRead, text = pcall(tern.fs.read, CONFIG_PATH, 1048576)
	if not okRead then
		return nil
	end
	local okJson, cfg = pcall(tern.json.decode, text)
	return if okJson then cfg else nil
end

local function load_bots(): { BotEntry }
	local out: { BotEntry } = {}
	local cfg = read_config()
	if cfg and type(cfg.bots) == "table" then
		for id, b in cfg.bots do
			if not b.archived and type(id) == "string" and string.match(id, "^[a-z][a-z0-9%-]*$") then
				local t = b.tern or {}
				table.insert(out, {
					id = id,
					name = t.label or b.name or id,
					role = b.role or "Persistent Bot",
					keys = t.keys,
					icon = t.icon or "shield",
				})
			end
		end
	end
	if #out == 0 then
		out = {
			{ id = "red-commander", name = "Commander", role = "Red Citadel Commander", keys = { "ctrl+alt+1" }, icon = "shield" },
			{ id = "red-recon", name = "Recon", role = "Attack-Surface Mapper", keys = { "ctrl+alt+2" }, icon = "radar" },
			{ id = "red-exploit", name = "Exploit", role = "Adversary Operator", keys = { "ctrl+alt+3" }, icon = "flame" },
			{ id = "purple-reviewer", name = "Purple", role = "Purple Team Reviewer", keys = { "ctrl+alt+4" }, icon = "layers" },
			{ id = "threat-hunter", name = "Hunter", role = "Threat Hunter", keys = { "ctrl+alt+5" }, icon = "search" },
		}
	end
	table.sort(out, function(a, b)
		return a.id < b.id
	end)
	return out
end

local BOTS = load_bots()
local bot_status: { [string]: string } = {}

local function find_bot_pane(cx, bot_id: string): any
	local needle = "DMB_PERSISTENT_BOT=" .. bot_id .. " "
	for _, blk in cx.agents:list() do
		if type(blk.command) == "string" and blk.state ~= "exited" and string.find(blk.command, needle, 1, true) then
			return blk
		end
	end
	return nil
end

local function rescan(cx)
	for _, b in BOTS do
		local blk = find_bot_pane(cx, b.id)
		local status = if blk then blk.state else "off"
		if bot_status[b.id] ~= status then
			bot_status[b.id] = status
			tern.chrome.refresh()
		end
	end
end

local function focus_or_launch(cx, b: BotEntry)
	local existing = find_bot_pane(cx, b.id)
	if existing then
		cx.layout:focus(existing.pane)
		return
	end
	local key = "citadel:launching:" .. b.id
	local prev = tern.kv.get(key)
	if type(prev) == "number" and os.time() - prev < LAUNCH_GRACE_S then
		cx:toast("info", b.name .. " is starting", "Red Citadel pane opens shortly.")
		return
	end
	tern.kv.set(key, os.time())
	local cmd = "DMB_PERSISTENT_BOT=" .. b.id .. " " .. DMB_BIN .. " persistent run --bot " .. b.id
	local ok, pane = pcall(function()
		return cx.agents:start({ prompt = "", cwd = "~", command = cmd, how = "tab" })
	end)
	if not ok or not pane then
		tern.kv.set(key, nil)
		cx:toast("error", "Could not start " .. b.name, tostring(pane))
		return
	end
	rescan(cx)
end

local function open_manager(cx)
	if not cx:new_block("deepmodebot-citadel.manager", {}, "tab") then
		cx:toast("error", "Cannot open Red Citadel Manager", "Verify dmb binary at " .. DMB_BIN)
	end
end

tern.window.on_ready(function(cx)
	rescan(cx)
	tern.chrome.register({
		id = "citadel-manager",
		label = "Citadel",
		icon = "shield",
		tooltip = "Open Red Citadel Persistent Mode Manager (bots, shared spaces, token savings)",
		on_click = function(click_cx)
			open_manager(click_cx)
		end,
	})
	for _, b in BOTS do
		tern.chrome.register({
			id = "citadel-bot-" .. b.id,
			label = b.name,
			icon = b.icon or "shield",
			tooltip = b.role .. " (" .. (bot_status[b.id] or "off") .. ")",
			keys = b.keys,
			on_click = function(click_cx)
				focus_or_launch(click_cx, b)
			end,
		})
	end
end)

tern.window.on_event("agent_state", function(cx)
	rescan(cx)
end)

tern.window.on_uri("deepmodebot-citadel://launch/", function(cx, uri)
	local bot_id = string.match(uri, "^deepmodebot%-citadel://launch/([a-z][a-z0-9%-]*)$")
	if not bot_id then
		return
	end
	for _, b in BOTS do
		if b.id == bot_id then
			focus_or_launch(cx, b)
			return
		end
	end
	focus_or_launch(cx, { id = bot_id, name = bot_id, role = "Persistent Bot" })
end)
