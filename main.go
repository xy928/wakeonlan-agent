package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	mqtt "github.com/eclipse/paho.mqtt.golang"
	"github.com/kardianos/service"
	"gopkg.in/ini.v1"
)

// Config holds the application configuration
type Config struct {
	MQTTBroker        string
	MQTTPort          int
	MQTTUser          string
	MQTTPassword      string
	MQTTClientID      string
	HeartbeatTopic    string
	WakeTopic         string
	HeartbeatInterval time.Duration
	ConfigFile        string
	WebPort           int // For web config on OpenWRT
}

// Program struct for service
type Program struct {
	wg     sync.WaitGroup
	ctx    context.Context
	cancel context.CancelFunc
	config *Config
	client mqtt.Client
}

// Default values
const (
	defaultBroker            = "tcp://localhost:1883"
	defaultClientID          = "wakeonlan-agent"
	defaultHeartbeatTopic    = "wakeonlan/heartbeat"
	defaultWakeTopic         = "wakeonlan/wake"
	defaultHeartbeatInterval = 30 * time.Second
	defaultConfigFile        = "config.ini"
	defaultWebPort           = 8080
)

func main() {
	// 输出使用说明
	fmt.Println("Wake-on-LAN Agent")
	fmt.Println("Usage:")
	fmt.Println("  -install        Install as service")
	fmt.Println("  -uninstall      Uninstall service")
	fmt.Println("  -start          Start service")
	fmt.Println("  -stop           Stop service")
	fmt.Println("  -restart        Restart service")
	fmt.Println("  -config <file>  Path to config file (default: config.ini)")
	fmt.Println("  -createconfig   Create a default config file and exit")
	fmt.Println()
	// Parse flags
	var installService bool
	var uninstallService bool
	var startService bool
	var stopService bool
	var restartService bool
	var configFile string
	var createConfig bool

	flag.BoolVar(&createConfig, "createconfig", false, "Create a default config file and exit")

	flag.BoolVar(&installService, "install", false, "Install as service")
	flag.BoolVar(&uninstallService, "uninstall", false, "Uninstall service")
	flag.BoolVar(&startService, "start", false, "Start service")
	flag.BoolVar(&stopService, "stop", false, "Stop service")
	flag.BoolVar(&restartService, "restart", false, "Restart service")
	flag.StringVar(&configFile, "config", defaultConfigFile, "Path to config file")

	flag.Parse()

	// Load config
	cfg := loadConfig(configFile)

	// Service config
	svcConfig := &service.Config{
		Name:        "WakeOnLanAgent",
		DisplayName: "Wake On LAN Agent",
		Description: "MQTT-based Wake-on-LAN service",
		Arguments:   []string{"-config", configFile},
	}

	prg := &Program{}
	s, err := service.New(prg, svcConfig)
	if err != nil {
		log.Fatal(err)
	}

	if installService {
		err = s.Install()
		if err != nil {
			log.Fatalf("Failed to install: %v", err)
		}
		fmt.Println("Service installed")
		return
	}
	if uninstallService {
		err = s.Uninstall()
		if err != nil {
			log.Fatalf("Failed to uninstall: %v", err)
		}
		fmt.Println("Service uninstalled")
		return
	}
	if startService {
		err = s.Start()
		if err != nil {
			log.Fatalf("Failed to start: %v", err)
		}
		fmt.Println("Service started")
		return
	}
	if stopService {
		err = s.Stop()
		if err != nil {
			log.Fatalf("Failed to stop: %v", err)
		}
		fmt.Println("Service stopped")
		return
	}
	if restartService {
		err = s.Restart()
		if err != nil {
			log.Fatalf("Failed to restart: %v", err)
		}
		fmt.Println("Service restarted")
		return
	}
	if createConfig {
		if _, err := os.Stat(configFile); err == nil {
			log.Fatalf("Config file %s already exists", configFile)
		}
		// Create default config
		defaultConfig := `[mqtt]
broker = tcp://localhost:1883
port = 1883
user = user
password = password
client_id = wakeonlan-agent
heartbeat_topic = wakeonlan/heartbeat
wake_topic = wakeonlan/wake
heartbeat_interval = 30s
web_port = 8080
`
		if err := os.WriteFile(configFile, []byte(defaultConfig), 0644); err != nil {
			log.Fatalf("Failed to create config file: %v", err)
		}
		fmt.Println("Default config file created:", configFile)
		return
	}
	// Run as foreground or service
	if service.Interactive() {
		prg.StartForeground(cfg)
	} else {
		err = s.Run()
		if err != nil {
			log.Fatal(err)
		}
	}
}

// loadConfig loads from file or flags/environment
func loadConfig(configFile string) *Config {
	cfg := &Config{
		MQTTBroker:        defaultBroker,
		MQTTClientID:      defaultClientID,
		HeartbeatTopic:    defaultHeartbeatTopic,
		WakeTopic:         defaultWakeTopic,
		HeartbeatInterval: defaultHeartbeatInterval,
		ConfigFile:        configFile,
		WebPort:           defaultWebPort,
	}

	// Try to load from file
	if _, err := os.Stat(configFile); err == nil {
		iniCfg, err := ini.Load(configFile)
		if err != nil {
			log.Printf("Failed to load config file: %v, using defaults", err)
		} else {
			section := iniCfg.Section("mqtt")
			cfg.MQTTBroker = section.Key("broker").String()
			cfg.MQTTPort, _ = section.Key("port").Int()
			cfg.MQTTUser = section.Key("user").String()
			cfg.MQTTPassword = section.Key("password").String()
			cfg.MQTTClientID = section.Key("client_id").MustString(defaultClientID)
			cfg.HeartbeatTopic = section.Key("heartbeat_topic").MustString(defaultHeartbeatTopic)
			cfg.WakeTopic = section.Key("wake_topic").MustString(defaultWakeTopic)
			intervalStr := section.Key("heartbeat_interval").String()
			if interval, err := time.ParseDuration(intervalStr); err == nil {
				cfg.HeartbeatInterval = interval
			}
			cfg.WebPort, _ = section.Key("web_port").Int()
		}
	}

	// Override with env vars if set
	if envBroker := os.Getenv("MQTT_BROKER"); envBroker != "" {
		cfg.MQTTBroker = envBroker
	}
	// Similarly for others...

	return cfg
}

// Start service method
func (p *Program) Start(s service.Service) error {
	p.ctx, p.cancel = context.WithCancel(context.Background())
	p.wg.Add(1)
	go p.run()
	return nil
}

// Stop service method
func (p *Program) Stop(s service.Service) error {
	p.cancel()
	p.wg.Wait()
	return nil
}

// StartForeground for interactive mode
func (p *Program) StartForeground(cfg *Config) {
	p.ctx, p.cancel = context.WithCancel(context.Background())
	p.config = cfg
	p.wg.Add(1)
	go p.run()

	// Wait for signal
	sigChan := make(chan os.Signal, 1)
	signal.Notify(sigChan, syscall.SIGINT, syscall.SIGTERM)
	<-sigChan
	p.cancel()
	p.wg.Wait()
}

// run the main logic
func (p *Program) run() {
	defer p.wg.Done()

	// Setup MQTT
	opts := mqtt.NewClientOptions()
	opts.AddBroker(fmt.Sprintf("%s:%d", p.config.MQTTBroker, p.config.MQTTPort))
	opts.SetClientID(p.config.MQTTClientID)
	opts.SetUsername(p.config.MQTTUser)
	opts.SetPassword(p.config.MQTTPassword)
	opts.SetAutoReconnect(true)
	opts.SetMaxReconnectInterval(10 * time.Second)
	opts.SetOnConnectHandler(p.onConnect)
	opts.SetConnectionLostHandler(func(client mqtt.Client, err error) {
		log.Printf("Connection lost: %v", err)
	})

	p.client = mqtt.NewClient(opts)
	if token := p.client.Connect(); token.Wait() && token.Error() != nil {
		log.Fatalf("Failed to connect to MQTT: %v", token.Error())
	}

	// If on OpenWRT or need web config, start HTTP server
	if runtime.GOOS == "linux" && isOpenWRT() { // Detect OpenWRT somehow
		go p.startWebServer()
	}

	// Wait for context done
	<-p.ctx.Done()
	if p.client.IsConnected() {
		p.client.Disconnect(250)
	}
}

// onConnect handler
func (p *Program) onConnect(client mqtt.Client) {
	log.Println("Connected to MQTT")

	// Subscribe to wake topic
	token := client.Subscribe(p.config.WakeTopic, 1, p.wakeHandler)
	token.Wait()
	if token.Error() != nil {
		log.Printf("Subscribe error: %v", token.Error())
	}

	// Start heartbeat
	go p.heartbeat()
}

// heartbeat sends periodic heartbeats
func (p *Program) heartbeat() {
	ticker := time.NewTicker(p.config.HeartbeatInterval)
	defer ticker.Stop()

	for {
		select {
		case <-p.ctx.Done():
			return
		case <-ticker.C:
			if p.client.IsConnected() {
				token := p.client.Publish(p.config.HeartbeatTopic, 1, false, "online")
				token.Wait()
				if token.Error() != nil {
					log.Printf("Heartbeat publish error: %v", token.Error())
				}
			}
		}
	}
}

// wakeHandler processes wake commands
func (p *Program) wakeHandler(client mqtt.Client, msg mqtt.Message) {
	payload := string(msg.Payload())
	log.Printf("Received wake command: %s", payload)

	// Assume payload is MAC address, e.g., "00:11:22:33:44:55"
	mac := parseMAC(payload)
	if mac == nil {
		log.Println("Invalid MAC address")
		return
	}

	err := sendMagicPacket(mac)
	if err != nil {
		log.Printf("Failed to send magic packet: %v", err)
	} else {
		log.Println("Magic packet sent")
	}
}

// parseMAC parses MAC address string to byte array
func parseMAC(s string) []byte {
	s = strings.TrimSpace(s)
	s = strings.ReplaceAll(s, "-", ":")
	parts := strings.Split(s, ":")
	if len(parts) != 6 {
		return nil
	}
	mac := make([]byte, 6)
	for i, part := range parts {
		val, err := strconv.ParseUint(part, 16, 8)
		if err != nil {
			return nil
		}
		mac[i] = byte(val)
	}
	return mac
}

// sendMagicPacket sends WoL magic packet
func sendMagicPacket(mac []byte) error {
	packet := make([]byte, 102)
	copy(packet[:6], []byte{0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF})
	for i := 6; i < 102; i += 6 {
		copy(packet[i:i+6], mac)
	}

	conn, err := net.Dial("udp", "255.255.255.255:9")
	if err != nil {
		return err
	}
	defer conn.Close()

	_, err = conn.Write(packet)
	return err
}

// startWebServer starts a simple HTTP server for config (for OpenWRT web integration)
func (p *Program) startWebServer() {
	// Serve static files (CSS, JS)
	http.HandleFunc("/", p.handleWebRoot)
	http.HandleFunc("/config", p.handleConfig)
	http.HandleFunc("/save", p.handleSaveConfig)

	log.Printf("Starting web server on :%d", p.config.WebPort)
	log.Fatal(http.ListenAndServe(fmt.Sprintf(":%d", p.config.WebPort), nil))
}

// handleWebRoot serves the main configuration page
func (p *Program) handleWebRoot(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/" {
		http.NotFound(w, r)
		return
	}

	// Load current config
	currentConfig := p.loadCurrentConfig()

	html := `<!DOCTYPE html>
<html>
<head>
    <title>Wake-on-LAN 配置</title>
    <meta charset="utf-8">
    <meta name="viewport" content="width=device-width, initial-scale=1">
    <style>
        body { font-family: Arial, sans-serif; margin: 20px; background: #f4f4f4; }
        .container { max-width: 800px; margin: 0 auto; background: white; padding: 20px; border-radius: 5px; box-shadow: 0 2px 5px rgba(0,0,0,0.1); }
        h1 { color: #333; border-bottom: 2px solid #4CAF50; padding-bottom: 10px; }
        .form-group { margin-bottom: 15px; }
        label { display: block; margin-bottom: 5px; font-weight: bold; color: #555; }
        input[type="text"], input[type="password"], input[type="number"] {
            width: 100%; padding: 8px; border: 1px solid #ddd; border-radius: 3px; box-sizing: border-box;
        }
        .btn { background: #4CAF50; color: white; padding: 10px 20px; border: none; border-radius: 3px; cursor: pointer; margin-right: 10px; }
        .btn:hover { background: #45a049; }
        .btn-danger { background: #f44336; }
        .btn-danger:hover { background: #da190b; }
        .status { padding: 10px; margin: 10px 0; border-radius: 3px; }
        .success { background: #d4edda; color: #155724; border: 1px solid #c3e6cb; }
        .error { background: #f8d7da; color: #721c24; border: 1px solid #f5c6cb; }
        .info { background: #d1ecf1; color: #0c5460; border: 1px solid #bee5eb; }
    </style>
</head>
<body>
    <div class="container">
        <h1>Wake-on-LAN Agent 配置</h1>
        <div class="info status">
            <strong>系统信息:</strong> OpenWRT LuCI 风格配置界面
        </div>

        <form method="post" action="/save">
            <div class="form-group">
                <label for="broker">MQTT Broker地址:</label>
                <input type="text" id="broker" name="broker" value="` + currentConfig.MQTTBroker + `" required>
            </div>

            <div class="form-group">
                <label for="port">MQTT 端口:</label>
                <input type="number" id="port" name="port" value="` + fmt.Sprintf("%d", currentConfig.MQTTPort) + `" min="1" max="65535" required>
            </div>

            <div class="form-group">
                <label for="user">MQTT 用户名:</label>
                <input type="text" id="user" name="user" value="` + currentConfig.MQTTUser + `">
            </div>

            <div class="form-group">
                <label for="password">MQTT 密码:</label>
                <input type="password" id="password" name="password" value="` + currentConfig.MQTTPassword + `">
            </div>

            <div class="form-group">
                <label for="client_id">MQTT Client ID:</label>
                <input type="text" id="client_id" name="client_id" value="` + currentConfig.MQTTClientID + `" required>
            </div>

            <div class="form-group">
                <label for="heartbeat_topic">心跳主题:</label>
                <input type="text" id="heartbeat_topic" name="heartbeat_topic" value="` + currentConfig.HeartbeatTopic + `" required>
            </div>

            <div class="form-group">
                <label for="wake_topic">唤醒主题:</label>
                <input type="text" id="wake_topic" name="wake_topic" value="` + currentConfig.WakeTopic + `" required>
            </div>

            <div class="form-group">
                <label for="heartbeat_interval">心跳间隔 (秒):</label>
                <input type="number" id="heartbeat_interval" name="heartbeat_interval" value="` + fmt.Sprintf("%.0f", currentConfig.HeartbeatInterval.Seconds()) + `" min="10" required>
            </div>

            <div class="form-group">
                <label for="web_port">Web端口:</label>
                <input type="number" id="web_port" name="web_port" value="` + fmt.Sprintf("%d", currentConfig.WebPort) + `" min="1" max="65535" required>
            </div>

            <button type="submit" class="btn">保存配置</button>
            <button type="button" class="btn btn-danger" onclick="window.location.reload()">重置</button>
        </form>

        <div style="margin-top: 20px; padding-top: 20px; border-top: 1px solid #eee;">
            <h3>服务状态</h3>
            <div id="status">正在检查服务状态...</div>
        </div>
    </div>

    <script>
        // 简单的状态检查
        function checkStatus() {
            fetch('/config')
                .then(response => response.json())
                .then(data => {
                    document.getElementById('status').innerHTML = '<span style="color: green;">✓ 服务运行正常</span>';
                })
                .catch(error => {
                    document.getElementById('status').innerHTML = '<span style="color: red;">✗ 服务状态未知</span>';
                });
        }

        // 页面加载时检查状态
        window.onload = function() {
            checkStatus();
        };
    </script>
</body>
</html>`

	w.Write([]byte(html))
}

// loadCurrentConfig loads current configuration for web display
func (p *Program) loadCurrentConfig() *Config {
	// Create a copy of current config
	return &Config{
		MQTTBroker:        p.config.MQTTBroker,
		MQTTPort:          p.config.MQTTPort,
		MQTTUser:          p.config.MQTTUser,
		MQTTPassword:      p.config.MQTTPassword,
		MQTTClientID:      p.config.MQTTClientID,
		HeartbeatTopic:    p.config.HeartbeatTopic,
		WakeTopic:         p.config.WakeTopic,
		HeartbeatInterval: p.config.HeartbeatInterval,
		WebPort:           p.config.WebPort,
	}
}

// handleConfig returns current config as JSON for status checking
func (p *Program) handleConfig(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")

	currentConfig := p.loadCurrentConfig()
	response := map[string]interface{}{
		"status":    "running",
		"broker":    currentConfig.MQTTBroker,
		"port":      currentConfig.MQTTPort,
		"client_id": currentConfig.MQTTClientID,
	}

	json.NewEncoder(w).Encode(response)
}

// handleSaveConfig processes form submission and saves config
func (p *Program) handleSaveConfig(w http.ResponseWriter, r *http.Request) {
	if r.Method != "POST" {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	// Parse form data
	if err := r.ParseForm(); err != nil {
		http.Error(w, "Invalid form data", http.StatusBadRequest)
		return
	}

	// Validate required fields
	requiredFields := []string{"broker", "port", "client_id", "heartbeat_topic", "wake_topic", "heartbeat_interval", "web_port"}
	for _, field := range requiredFields {
		if r.Form.Get(field) == "" {
			http.Error(w, "Missing required field: "+field, http.StatusBadRequest)
			return
		}
	}

	// Parse port
	port, err := strconv.Atoi(r.Form.Get("port"))
	if err != nil || port < 1 || port > 65535 {
		http.Error(w, "Invalid port number", http.StatusBadRequest)
		return
	}

	// Parse heartbeat interval
	interval, err := strconv.Atoi(r.Form.Get("heartbeat_interval"))
	if err != nil || interval < 10 {
		http.Error(w, "Invalid heartbeat interval (minimum 10 seconds)", http.StatusBadRequest)
		return
	}

	// Parse web port
	webPort, err := strconv.Atoi(r.Form.Get("web_port"))
	if err != nil || webPort < 1 || webPort > 65535 {
		http.Error(w, "Invalid web port number", http.StatusBadRequest)
		return
	}

	// Create new config
	newConfig := `[mqtt]
broker = ` + r.Form.Get("broker") + `
port = ` + r.Form.Get("port") + `
user = ` + r.Form.Get("user") + `
password = ` + r.Form.Get("password") + `
client_id = ` + r.Form.Get("client_id") + `
heartbeat_topic = ` + r.Form.Get("heartbeat_topic") + `
wake_topic = ` + r.Form.Get("wake_topic") + `
heartbeat_interval = ` + r.Form.Get("heartbeat_interval") + `s
web_port = ` + r.Form.Get("web_port") + `
`

	// Save to config file
	if err := os.WriteFile(p.config.ConfigFile, []byte(newConfig), 0644); err != nil {
		http.Error(w, "Failed to save configuration", http.StatusInternalServerError)
		return
	}

	// Show success page
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	fmt.Fprintf(w, `<!DOCTYPE html>
<html>
<head>
    <title>配置已保存</title>
    <meta charset="utf-8">
    <style>
        body { font-family: Arial, sans-serif; text-align: center; padding: 50px; background: #f4f4f4; }
        .success { background: #d4edda; color: #155724; padding: 20px; border-radius: 5px; margin: 20px auto; max-width: 400px; }
        .btn { background: #4CAF50; color: white; padding: 10px 20px; border: none; border-radius: 3px; cursor: pointer; text-decoration: none; display: inline-block; margin: 10px; }
    </style>
</head>
<body>
    <div class="success">
        <h2>✓ 配置已成功保存</h2>
        <p>新的配置已保存到配置文件中。</p>
        <p>请重启服务以应用新配置。</p>
        <a href="/" class="btn">返回配置页面</a>
    </div>
</body>
</html>`)
}

// isOpenWRT dummy check, in real impl check /etc/os-release or something
func isOpenWRT() bool {
	// For example:
	_, err := os.Stat("/etc/openwrt_release")
	return err == nil
}
