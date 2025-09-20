local fs = require "nixio.fs"
local sys = require "luci.sys"
local uci = require "luci.model.uci".cursor()

local m, s, o

m = Map("wakeonlan", translate("Wake-on-LAN Agent"),
	translate("MQTT-based Wake-on-LAN service configuration"))

s = m:section(TypedSection, "mqtt", translate("MQTT Settings"))
s.addremove = false
s.anonymous = true

o = s:option(Value, "broker", translate("Broker Address"))
o.datatype = "host"
o.placeholder = "tcp://localhost:1883"
o.rmempty = false

o = s:option(Value, "port", translate("Port"))
o.datatype = "port"
o.placeholder = "1883"
o.rmempty = false

o = s:option(Value, "user", translate("Username"))
o.placeholder = "user"

o = s:option(Value, "password", translate("Password"))
o.password = true
o.placeholder = "password"

o = s:option(Value, "client_id", translate("Client ID"))
o.placeholder = "wakeonlan-agent"
o.rmempty = false

s2 = m:section(TypedSection, "topics", translate("Topic Settings"))
s2.addremove = false
s2.anonymous = true

o = s2:option(Value, "heartbeat_topic", translate("Heartbeat Topic"))
o.placeholder = "wakeonlan/heartbeat"
o.rmempty = false

o = s2:option(Value, "wake_topic", translate("Wake Topic"))
o.placeholder = "wakeonlan/wake"
o.rmempty = false

s3 = m:section(TypedSection, "service", translate("Service Settings"))
s3.addremove = false
s3.anonymous = true

o = s3:option(Value, "heartbeat_interval", translate("Heartbeat Interval (seconds)"))
o.datatype = "range(10,3600)"
o.placeholder = "30"
o.rmempty = false

o = s3:option(Value, "web_port", translate("Web Port"))
o.datatype = "port"
o.placeholder = "8080"
o.rmempty = false

o = s3:option(Flag, "enabled", translate("Enable Service"))
o.default = "1"
o.rmempty = false

function m.on_commit(self, map)
	-- Restart service after configuration change
	local enabled = uci:get("wakeonlan", "service", "enabled")
	if enabled == "1" then
		sys.call("/etc/init.d/wakeonlan restart")
	end
end

return m
