module("luci.controller.wakeonlan", package.seeall)

function index()
	entry({"admin", "network", "wakeonlan"}, alias("admin", "network", "wakeonlan", "config"), _("Wake-on-LAN"), 60)
	entry({"admin", "network", "wakeonlan", "config"}, cbi("wakeonlan"), _("Configuration"), 10).dependent = true
	entry({"admin", "network", "wakeonlan", "status"}, call("action_status"), _("Status"), 20)
end

function action_status()
	luci.http.prepare_content("application/json")
	luci.http.write_json({
		status = "running",
		uptime = "1h 30m",
		mqtt_connected = true,
		last_wake = "Never"
	})
end
