// Spike S-5: can a Raspberry Pi on Wi-Fi pair a factory-reset Yeelight by itself,
// with no Yeelight app and no cloud? Throwaway tooling, not product code.
//
// Build:  GOOS=linux GOARCH=arm64 go build -o s5 .
// Run:    sudo ./s5                     inventory + wait for a reset + probe the hotspot
//
//	sudo ./s5 -provision          ...and also hand the bulb the home Wi-Fi
//	sudo ./s5 -inventory-only     LAN inventory only (no Wi-Fi switching)
//
// The Pi always goes back to its home Wi-Fi: on exit, on Ctrl-C, and, if this
// program dies, through a systemd timer armed before it leaves the home network.
// The report (default ./s5-report.json) has tokens redacted unless -show-token.
package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/md5"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"net"
	"os"
	"os/exec"
	"os/signal"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"
)

var (
	flagOut        = flag.String("out", "s5-report.json", "report path")
	flagWait       = flag.Duration("wait", 5*time.Minute, "how long to wait for a reset device's hotspot")
	flagAPTime     = flag.Duration("ap-time", 90*time.Second, "longest time to stay on the device hotspot")
	flagBackHome   = flag.Duration("back-after", 2*time.Minute, "after provisioning, how long to wait for the device on the home LAN")
	flagProvision  = flag.Bool("provision", false, "send the home Wi-Fi to the device (miIO.config_router)")
	flagExtra      = flag.String("provision-extra", "", `extra JSON fields for config_router, e.g. {"country_domain":"il","tz":"Asia/Jerusalem"}`)
	flagShowToken  = flag.Bool("show-token", false, "write tokens to the report in clear")
	flagInvOnly    = flag.Bool("inventory-only", false, "only scan the home LAN")
	flagSSIDRe     = flag.String("ssid", `(?i)^(yeelink|yeelight|xiaomi)-|miap`, "regexp for the device hotspot SSID")
	flagHome       = flag.String("home", "", "home NetworkManager profile (default: the active Wi-Fi one)")
	flagLANControl = flag.Bool("enable-lan", true, "turn LAN control on through miIO (on the hotspot before provisioning, and on the LAN if still off)")
	flagCheckIP    = flag.String("check-ip", "", "only test a device on the LAN with -token (miIO.info, get_prop, LAN control)")
	flagToken      = flag.String("token", "", "32-hex miIO token for -check-ip")
)

// ---------------------------------------------------------------- report

type Report struct {
	Started    time.Time         `json:"started"`
	Host       map[string]string `json:"host"`
	Home       *HomeInfo         `json:"home,omitempty"`
	Inventory  *Inventory        `json:"inventory,omitempty"`
	Hotspot    *Hotspot          `json:"hotspot,omitempty"`
	Provision  *Provision        `json:"provision,omitempty"`
	Restore    *Restore          `json:"restore,omitempty"`
	After      *Inventory        `json:"inventory_after,omitempty"`
	Check      *Check            `json:"check,omitempty"`
	Log        []string          `json:"log"`
	Finished   time.Time         `json:"finished"`
	showTokens bool
}

type HomeInfo struct {
	Profile   string `json:"profile"`
	Device    string `json:"device"`
	SSID      string `json:"ssid"`
	Gateway   string `json:"gateway"`
	NMVersion string `json:"nm_version"`
}

type Inventory struct {
	Yeelight []YeeDevice `json:"yeelight_lan"`
	MiIO     []MiioHello `json:"miio"`
}

type YeeDevice struct {
	IP       string            `json:"ip"`
	Headers  map[string]string `json:"headers"`
	IDLow32  uint32            `json:"id_low32"`
	Props    map[string]string `json:"props,omitempty"`
	PropsErr string            `json:"props_error,omitempty"`
	RTTms    int64             `json:"rtt_ms,omitempty"`
}

type MiioHello struct {
	IP        string `json:"ip"`
	DeviceID  uint32 `json:"device_id"`
	DeviceHex string `json:"device_id_hex"`
	Stamp     uint32 `json:"stamp"`
	TokenSeen bool   `json:"token_revealed"`
	Token     string `json:"token,omitempty"`
	Via       string `json:"via"`
	YeeLAN    bool   `json:"yeelight_lan_port_open"`
}

type Hotspot struct {
	Candidates   []string          `json:"candidates"`
	SSID         string            `json:"ssid"`
	FoundAfterS  float64           `json:"found_after_s"`
	ProfileSave  string            `json:"profile_save_mode"`
	ConnectS     float64           `json:"connect_s"`
	ConnectErr   string            `json:"connect_error,omitempty"`
	JoinAttempts int               `json:"join_attempts"`
	Address      string            `json:"address"`
	Gateway      string            `json:"gateway"`
	Hello        *MiioHello        `json:"hello,omitempty"`
	Info         json.RawMessage   `json:"miio_info,omitempty"`
	InfoErr      string            `json:"miio_info_error,omitempty"`
	TCP55443     bool              `json:"tcp_55443_open"`
	Yeelight1982 map[string]string `json:"yeelight_1982_reply,omitempty"`
	token        []byte
}

type Provision struct {
	APGetProp    json.RawMessage `json:"ap_get_prop,omitempty"`
	APGetPropErr string          `json:"ap_get_prop_error,omitempty"`
	APLanCtrl    json.RawMessage `json:"ap_set_ps_lan_reply,omitempty"`
	APLanCtrlErr string          `json:"ap_set_ps_lan_error,omitempty"`
	Sent         map[string]any  `json:"sent"`
	Reply        json.RawMessage `json:"reply,omitempty"`
	Err          string          `json:"error,omitempty"`
	SeenOnLANS   float64         `json:"seen_on_lan_after_s,omitempty"`
	LANIP        string          `json:"lan_ip,omitempty"`
	AfterOnLAN   *Check          `json:"check_on_lan,omitempty"`
}

// Check is what a token and the LAN protocol can do with one device on the LAN.
type Check struct {
	IP          string            `json:"ip"`
	Hello       *MiioHello        `json:"hello,omitempty"`
	TokenOK     bool              `json:"token_ok"`
	TokenTries  int               `json:"token_tries"`
	TokenErr    string            `json:"token_error,omitempty"`
	TokenOKAtS  float64           `json:"token_ok_after_s,omitempty"`
	Info        json.RawMessage   `json:"miio_info,omitempty"`
	MiioProp    json.RawMessage   `json:"miio_get_prop,omitempty"`
	LANOn       bool              `json:"lan_control_on"`
	LANOnAtS    float64           `json:"lan_on_after_s,omitempty"`
	EnableReply json.RawMessage   `json:"set_ps_reply,omitempty"`
	EnableErr   string            `json:"set_ps_error,omitempty"`
	LANAfter    *bool             `json:"lan_control_after_enable,omitempty"`
	LANProps    map[string]string `json:"lan_props,omitempty"`
}

type Restore struct {
	How        string  `json:"how"`
	Seconds    float64 `json:"seconds"`
	Err        string  `json:"error,omitempty"`
	GatewayOK  bool    `json:"gateway_reachable"`
	TimerArmed bool    `json:"safety_timer_armed"`
}

var rep = &Report{Started: time.Now(), Host: map[string]string{}}

func logf(format string, a ...any) {
	line := fmt.Sprintf(format, a...)
	fmt.Printf("[%s] %s\n", time.Now().Format("15:04:05"), line)
	rep.Log = append(rep.Log, time.Now().Format("15:04:05 ")+line)
}

func (r *Report) save() {
	r.Finished = time.Now()
	if !r.showTokens {
		redact := func(h *MiioHello) {
			if h != nil && h.Token != "" {
				h.Token = h.Token[:4] + "…redacted"
			}
		}
		if r.Inventory != nil {
			for i := range r.Inventory.MiIO {
				redact(&r.Inventory.MiIO[i])
			}
		}
		if r.Hotspot != nil {
			redact(r.Hotspot.Hello)
			r.Hotspot.Info = redactJSON(r.Hotspot.Info)
		}
		if r.Check != nil {
			r.Check.Info = redactJSON(r.Check.Info)
		}
		if r.Provision != nil && r.Provision.AfterOnLAN != nil {
			r.Provision.AfterOnLAN.Info = redactJSON(r.Provision.AfterOnLAN.Info)
		}
	}
	b, _ := json.MarshalIndent(r, "", "  ")
	if err := os.WriteFile(*flagOut, b, 0o600); err != nil {
		fmt.Fprintln(os.Stderr, "cannot write report:", err)
		os.Stdout.Write(b)
		return
	}
	fmt.Printf("\nReport written to %s. Paste its contents back to Claude.\n", *flagOut)
}

var tokenField = regexp.MustCompile(`"token"\s*:\s*"([0-9a-fA-F]{4})[0-9a-fA-F]*"`)

// redactJSON hides a "token" field (miIO.info repeats the device token).
func redactJSON(b json.RawMessage) json.RawMessage {
	if b == nil {
		return nil
	}
	return tokenField.ReplaceAll(b, []byte(`"token":"${1}…redacted"`))
}

// ---------------------------------------------------------------- main

func main() {
	flag.Parse()
	rep.showTokens = *flagShowToken
	ssidRe := regexp.MustCompile(*flagSSIDRe)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	defer rep.save()

	if os.Geteuid() != 0 && !*flagInvOnly && *flagCheckIP == "" {
		logf("run as root (sudo): switching Wi-Fi and arming the safety timer need it")
		return
	}
	rep.Host["kernel"] = sh("uname", "-r")
	rep.Host["os"] = firstMatch(readFile("/etc/os-release"), `PRETTY_NAME="([^"]+)"`)

	if *flagCheckIP != "" {
		tok, err := hex.DecodeString(*flagToken)
		if err != nil || len(tok) != 16 {
			logf("-check-ip needs -token with 32 hex digits")
			return
		}
		logf("== check %s with the given token", *flagCheckIP)
		rep.Check = checkDevice(ctx, *flagCheckIP, tok, 20*time.Second)
		return
	}

	logf("== step 1: LAN inventory on the home network")
	rep.Inventory = inventory(ctx)
	if *flagInvOnly || ctx.Err() != nil {
		return
	}

	home, err := homeInfo()
	if err != nil {
		logf("cannot find the home Wi-Fi profile: %v", err)
		return
	}
	rep.Home = home
	logf("home: profile %q on %s, ssid %q, gateway %s, NetworkManager %s", home.Profile, home.Device, home.SSID, home.Gateway, home.NMVersion)

	var password string
	if *flagProvision {
		password, err = readSecret(fmt.Sprintf("Password for home Wi-Fi %q (sent only to the bulb, never saved): ", home.SSID))
		if err != nil || password == "" {
			logf("no password read (%v); continuing without -provision", err)
			*flagProvision = false
		}
	}

	logf("== step 2: factory-reset ONE Yeelight now (e.g. power-cycle it 5 times, or hold its reset button).")
	logf("   waiting up to %s for its hotspot (%s)...", *flagWait, *flagSSIDRe)
	hs := &Hotspot{}
	rep.Hotspot = hs
	start := time.Now()
	for hs.SSID == "" {
		if ctx.Err() != nil || time.Since(start) > *flagWait {
			logf("no device hotspot appeared; stopping")
			return
		}
		_, _ = run(15*time.Second, "nmcli", "device", "wifi", "rescan", "ifname", home.Device)
		out, _ := run(15*time.Second, "nmcli", "-t", "-f", "SSID,SIGNAL,SECURITY", "device", "wifi", "list", "ifname", home.Device, "--rescan", "no")
		for _, line := range strings.Split(out, "\n") {
			ssid := strings.SplitN(unescapeNM(line), ":", 2)[0]
			if ssid != "" && ssidRe.MatchString(ssid) {
				if !contains(hs.Candidates, line) {
					hs.Candidates = append(hs.Candidates, line)
				}
				if hs.SSID == "" {
					hs.SSID = ssid
				}
			}
		}
		if hs.SSID == "" {
			sleep(ctx, 5*time.Second)
		}
	}
	hs.FoundAfterS = time.Since(start).Seconds()
	logf("found hotspot %q after %.0fs (all candidates: %v)", hs.SSID, hs.FoundAfterS, hs.Candidates)

	// ---- leave home: safety net first
	restore := &Restore{}
	rep.Restore = restore
	budget := *flagAPTime + 4*time.Minute
	_, _ = run(5*time.Second, "systemctl", "stop", "s5-restore.timer", "s5-restore.service")
	if _, err := run(10*time.Second, "systemd-run", "--unit=s5-restore", "--on-active="+strconv.Itoa(int(budget.Seconds())),
		"/usr/bin/nmcli", "connection", "up", "id", home.Profile); err != nil {
		logf("cannot arm the safety timer (%v); not leaving the home Wi-Fi", err)
		return
	}
	restore.TimerArmed = true
	logf("safety timer armed: the Pi rejoins %q within %s whatever happens", home.Profile, budget)

	backHome := func() {
		t := time.Now()
		_, _ = run(10*time.Second, "nmcli", "connection", "down", "id", "s5-yeelight-ap")
		_, _ = run(10*time.Second, "nmcli", "connection", "delete", "id", "s5-yeelight-ap")
		_, err := run(60*time.Second, "nmcli", "--wait", "45", "connection", "up", "id", home.Profile)
		restore.Seconds = time.Since(t).Seconds()
		restore.How = "nmcli connection up"
		if err != nil {
			restore.Err = err.Error()
		}
		restore.GatewayOK = ping(home.Gateway)
		if restore.GatewayOK {
			_, _ = run(5*time.Second, "systemctl", "stop", "s5-restore.timer", "s5-restore.service")
			logf("back on home Wi-Fi in %.1fs; safety timer cancelled", restore.Seconds)
		} else {
			logf("home gateway NOT reachable yet (%v); the safety timer stays armed", err)
		}
	}
	defer func() {
		if restore.How == "" {
			backHome()
		}
	}()

	logf("== step 3: joining the device hotspot")
	if err := joinHotspot(hs, home.Device); err != nil {
		hs.ConnectErr = err.Error()
		logf("could not join the hotspot: %v", err)
		backHome()
		return
	}
	logf("on hotspot: address %s, gateway %s (joined in %.1fs, profile save=%s)", hs.Address, hs.Gateway, hs.ConnectS, hs.ProfileSave)
	apDeadline := time.Now().Add(*flagAPTime)

	probeHotspot(ctx, hs)

	if *flagProvision && hs.token != nil && ctx.Err() == nil && time.Now().Before(apDeadline) {
		logf("== step 4: provisioning the device with home Wi-Fi %q", home.SSID)
		rep.Provision = provision(hs, home.SSID, password)
	} else if *flagProvision {
		logf("skipping provisioning: no token revealed on the hotspot")
	}

	logf("== step 5: back to home Wi-Fi")
	backHome()

	if rep.Provision != nil && rep.Provision.Err == "" && hs.Hello != nil {
		afterProvision(ctx, hs)
	}
	logf("== step 6: LAN inventory after")
	rep.After = inventory(ctx)
	if rep.Provision != nil {
		logf("next manual check: power-cycle the provisioned device, wait 1 min, run `sudo ./s5 -inventory-only -out s5-after-powercycle.json`")
	}
}

// ---------------------------------------------------------------- LAN inventory

func inventory(ctx context.Context) *Inventory {
	inv := &Inventory{}
	inv.Yeelight = yeeDiscover(nil, 4*time.Second)
	for i := range inv.Yeelight {
		d := &inv.Yeelight[i]
		t := time.Now()
		d.Props, d.PropsErr = yeeGetProp(d.IP)
		d.RTTms = time.Since(t).Milliseconds()
		logf("yeelight LAN: %s model=%s fw=%s id=%s (low32=%d) props=%v %s", d.IP, d.Headers["model"], d.Headers["fw_ver"], d.Headers["id"], d.IDLow32, d.Props, d.PropsErr)
	}
	targets := []string{"255.255.255.255"}
	for _, d := range inv.Yeelight {
		targets = append(targets, d.IP)
	}
	inv.MiIO = miioHellos(targets, 4*time.Second)
	for i := range inv.MiIO {
		h := &inv.MiIO[i]
		h.YeeLAN = tcpOpen(h.IP, 55443)
		match := ""
		for _, d := range inv.Yeelight {
			if d.IDLow32 == h.DeviceID {
				match = " = yeelight " + d.Headers["model"] + " at " + d.IP
			}
		}
		logf("miIO: %s device_id=%d (%s) via %s token_revealed=%v lan_port_open=%v%s", h.IP, h.DeviceID, h.DeviceHex, h.Via, h.TokenSeen, h.YeeLAN, match)
	}
	_ = ctx
	return inv
}

func yeeDiscover(target *net.UDPAddr, wait time.Duration) []YeeDevice {
	if target == nil {
		target = &net.UDPAddr{IP: net.IPv4(239, 255, 255, 250), Port: 1982}
	}
	c, err := net.ListenUDP("udp4", nil)
	if err != nil {
		logf("udp listen: %v", err)
		return nil
	}
	defer c.Close()
	msg := []byte("M-SEARCH * HTTP/1.1\r\nHOST: 239.255.255.250:1982\r\nMAN: \"ssdp:discover\"\r\nST: wifi_bulb\r\n")
	for i := 0; i < 3; i++ {
		_, _ = c.WriteToUDP(msg, target)
	}
	seen := map[string]YeeDevice{}
	_ = c.SetReadDeadline(time.Now().Add(wait))
	buf := make([]byte, 4096)
	for {
		n, from, err := c.ReadFromUDP(buf)
		if err != nil {
			break
		}
		h := map[string]string{}
		for _, line := range strings.Split(string(buf[:n]), "\r\n") {
			if k, v, ok := strings.Cut(line, ":"); ok {
				h[strings.ToLower(strings.TrimSpace(k))] = strings.TrimSpace(v)
			}
		}
		d := YeeDevice{IP: from.IP.String(), Headers: h}
		if id, err := strconv.ParseUint(strings.TrimPrefix(h["id"], "0x"), 16, 64); err == nil {
			d.IDLow32 = uint32(id)
		}
		seen[d.IP] = d
	}
	out := make([]YeeDevice, 0, len(seen))
	for _, d := range seen {
		out = append(out, d)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].IP < out[j].IP })
	return out
}

func yeeGetProp(ip string) (map[string]string, string) {
	names := []string{"power", "bright", "ct", "rgb", "hue", "sat", "color_mode", "flowing", "name",
		"bg_power", "bg_bright", "bg_ct", "bg_rgb", "bg_lmode", "active_mode", "nl_br", "main_power", "music_on", "delayoff"}
	c, err := net.DialTimeout("tcp", net.JoinHostPort(ip, "55443"), 3*time.Second)
	if err != nil {
		return nil, err.Error()
	}
	defer c.Close()
	req, _ := json.Marshal(map[string]any{"id": 1, "method": "get_prop", "params": names})
	_, _ = c.Write(append(req, '\r', '\n'))
	_ = c.SetReadDeadline(time.Now().Add(3 * time.Second))
	sc := bufio.NewScanner(c)
	for sc.Scan() {
		var r struct {
			ID     int      `json:"id"`
			Result []string `json:"result"`
			Error  any      `json:"error"`
		}
		if json.Unmarshal(sc.Bytes(), &r) != nil || r.ID != 1 {
			continue // a props notification
		}
		if r.Error != nil {
			return nil, fmt.Sprint(r.Error)
		}
		m := map[string]string{}
		for i, n := range names {
			if i < len(r.Result) && r.Result[i] != "" {
				m[n] = r.Result[i]
			}
		}
		return m, ""
	}
	return nil, "no reply"
}

// ---------------------------------------------------------------- miIO

var helloPkt = append([]byte{0x21, 0x31, 0x00, 0x20}, bytes.Repeat([]byte{0xff}, 28)...)

func parseHello(ip string, b []byte, via string) (MiioHello, bool) {
	if len(b) < 32 || b[0] != 0x21 || b[1] != 0x31 {
		return MiioHello{}, false
	}
	h := MiioHello{IP: ip, Via: via}
	h.DeviceID = binary.BigEndian.Uint32(b[8:12])
	h.DeviceHex = fmt.Sprintf("%08x", h.DeviceID)
	h.Stamp = binary.BigEndian.Uint32(b[12:16])
	tok := b[16:32]
	if !bytes.Equal(tok, bytes.Repeat([]byte{0xff}, 16)) && !bytes.Equal(tok, make([]byte, 16)) {
		h.TokenSeen = true
		h.Token = hex.EncodeToString(tok)
	}
	return h, true
}

func miioHellos(targets []string, wait time.Duration) []MiioHello {
	c, err := net.ListenUDP("udp4", nil)
	if err != nil {
		logf("udp listen: %v", err)
		return nil
	}
	defer c.Close()
	for i := 0; i < 3; i++ {
		for _, t := range targets {
			_, _ = c.WriteToUDP(helloPkt, &net.UDPAddr{IP: net.ParseIP(t), Port: 54321})
		}
	}
	seen := map[string]MiioHello{}
	_ = c.SetReadDeadline(time.Now().Add(wait))
	buf := make([]byte, 1024)
	for {
		n, from, err := c.ReadFromUDP(buf)
		if err != nil {
			break
		}
		via := "broadcast"
		if contains(targets, from.IP.String()) {
			via = "unicast"
		}
		if h, ok := parseHello(from.IP.String(), buf[:n], via); ok {
			if old, dup := seen[h.IP]; dup && old.Via == "unicast" {
				h.Via = "unicast+broadcast"
			}
			seen[h.IP] = h
		}
	}
	out := make([]MiioHello, 0, len(seen))
	for _, h := range seen {
		out = append(out, h)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].IP < out[j].IP })
	return out
}

// miioClient speaks the encrypted miIO protocol (AES-128-CBC; key = md5(token), iv = md5(key+token)).
type miioClient struct {
	addr    *net.UDPAddr
	token   []byte
	did     uint32
	stamp   uint32
	stampAt time.Time
	nextID  int
}

func newMiio(ip string, token []byte) (*miioClient, error) {
	m := &miioClient{addr: &net.UDPAddr{IP: net.ParseIP(ip), Port: 54321}, token: token, nextID: 1000}
	return m, m.handshake()
}

func (m *miioClient) handshake() error {
	c, err := net.DialUDP("udp4", nil, m.addr)
	if err != nil {
		return err
	}
	defer c.Close()
	buf := make([]byte, 1024)
	for i := 0; i < 3; i++ {
		_, _ = c.Write(helloPkt)
		_ = c.SetReadDeadline(time.Now().Add(2 * time.Second))
		n, err := c.Read(buf)
		if err != nil {
			continue
		}
		if h, ok := parseHello(m.addr.IP.String(), buf[:n], "unicast"); ok {
			m.did, m.stamp, m.stampAt = h.DeviceID, h.Stamp, time.Now()
			return nil
		}
	}
	return errors.New("no hello reply")
}

func (m *miioClient) keys() (key, iv []byte) {
	k := md5.Sum(m.token)
	v := md5.Sum(append(k[:], m.token...))
	return k[:], v[:]
}

// encode builds one encrypted miIO packet: 32-byte header (magic, length,
// zero, device id, stamp, md5(header[:16]+token+data)) then AES-CBC/PKCS7 data.
func (m *miioClient) encode(body []byte, stamp uint32) []byte {
	key, iv := m.keys()
	blk, _ := aes.NewCipher(key)
	pad := aes.BlockSize - len(body)%aes.BlockSize
	plain := append(append([]byte{}, body...), bytes.Repeat([]byte{byte(pad)}, pad)...)
	enc := make([]byte, len(plain))
	cipher.NewCBCEncrypter(blk, iv).CryptBlocks(enc, plain)

	pkt := make([]byte, 32+len(enc))
	binary.BigEndian.PutUint16(pkt[0:], 0x2131)
	binary.BigEndian.PutUint16(pkt[2:], uint16(len(pkt)))
	binary.BigEndian.PutUint32(pkt[8:], m.did)
	binary.BigEndian.PutUint32(pkt[12:], stamp)
	copy(pkt[32:], enc)
	sum := md5.Sum(append(append(append([]byte{}, pkt[:16]...), m.token...), enc...))
	copy(pkt[16:32], sum[:])
	return pkt
}

func (m *miioClient) call(method string, params any) (json.RawMessage, error) {
	m.nextID++
	if params == nil {
		params = []any{}
	}
	body, _ := json.Marshal(map[string]any{"id": m.nextID, "method": method, "params": params})
	pkt := m.encode(body, m.stamp+uint32(time.Since(m.stampAt).Seconds())+1)
	key, iv := m.keys()
	blk, _ := aes.NewCipher(key)

	c, err := net.DialUDP("udp4", nil, m.addr)
	if err != nil {
		return nil, err
	}
	defer c.Close()
	buf := make([]byte, 4096)
	for try := 0; try < 3; try++ {
		_, _ = c.Write(pkt)
		_ = c.SetReadDeadline(time.Now().Add(3 * time.Second))
		n, err := c.Read(buf)
		if err != nil {
			continue
		}
		if n <= 32 {
			continue
		}
		data := buf[32:n]
		if len(data)%aes.BlockSize != 0 {
			return nil, fmt.Errorf("reply not block aligned (%d bytes)", len(data))
		}
		dec := make([]byte, len(data))
		cipher.NewCBCDecrypter(blk, iv).CryptBlocks(dec, data)
		if p := int(dec[len(dec)-1]); p > 0 && p <= aes.BlockSize && p <= len(dec) {
			dec = dec[:len(dec)-p]
		}
		dec = bytes.TrimRight(dec, "\x00")
		var r struct {
			ID     int             `json:"id"`
			Result json.RawMessage `json:"result"`
			Error  json.RawMessage `json:"error"`
		}
		if err := json.Unmarshal(dec, &r); err != nil {
			return json.RawMessage(strconv.Quote(string(dec))), fmt.Errorf("undecodable reply: %v", err)
		}
		if len(r.Error) > 0 {
			return r.Error, fmt.Errorf("device error: %s", r.Error)
		}
		return r.Result, nil
	}
	return nil, errors.New("no reply (wrong token, or the device ignores miIO)")
}

// ---------------------------------------------------------------- hotspot

func joinHotspot(hs *Hotspot, ifname string) error {
	t := time.Now()
	_, _ = run(10*time.Second, "nmcli", "connection", "delete", "id", "s5-yeelight-ap")
	args := []string{"connection", "add", "type", "wifi", "ifname", ifname, "con-name", "s5-yeelight-ap",
		"ssid", hs.SSID, "connection.autoconnect", "no", "ipv4.method", "auto", "ipv6.method", "disabled"}
	// "save no" keeps the profile in RAM only (no SD write); record whether this NM supports it.
	if _, err := run(15*time.Second, "nmcli", append(append([]string{}, args[:2]...), append([]string{"save", "no"}, args[2:]...)...)...); err == nil {
		hs.ProfileSave = "no (in memory)"
	} else {
		logf("`nmcli connection add save no` failed (%v); using a saved profile that is deleted afterwards", err)
		if _, err := run(15*time.Second, "nmcli", args...); err != nil {
			return err
		}
		hs.ProfileSave = "yes (deleted afterwards)"
	}
	// A hotspot seen right after a reset may still be coming up: retry, rescanning in between.
	var err error
	for hs.JoinAttempts = 1; hs.JoinAttempts <= 4; hs.JoinAttempts++ {
		if _, err = run(35*time.Second, "nmcli", "--wait", "25", "connection", "up", "id", "s5-yeelight-ap"); err == nil {
			break
		}
		logf("join attempt %d failed: %v", hs.JoinAttempts, err)
		_, _ = run(15*time.Second, "nmcli", "device", "wifi", "rescan", "ifname", ifname, "ssid", hs.SSID)
		time.Sleep(5 * time.Second)
	}
	if err != nil {
		return err
	}
	hs.ConnectS = time.Since(t).Seconds()
	out, _ := run(10*time.Second, "nmcli", "-g", "IP4.ADDRESS,IP4.GATEWAY", "device", "show", ifname)
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if len(lines) > 0 {
		hs.Address = lines[0]
	}
	if len(lines) > 1 {
		hs.Gateway = strings.TrimSpace(lines[1])
	}
	if hs.Gateway == "" {
		hs.Gateway = "192.168.13.1" // the usual Yeelight hotspot address
		logf("no gateway from DHCP; trying %s", hs.Gateway)
	}
	return nil
}

func probeHotspot(ctx context.Context, hs *Hotspot) {
	hellos := miioHellos([]string{hs.Gateway, "255.255.255.255"}, 4*time.Second)
	for i := range hellos {
		if hellos[i].IP == hs.Gateway || hs.Hello == nil {
			h := hellos[i]
			hs.Hello = &h
		}
	}
	if hs.Hello == nil {
		logf("no miIO hello reply on the hotspot")
	} else {
		logf("hotspot miIO hello: device_id=%d (%s) token_revealed=%v", hs.Hello.DeviceID, hs.Hello.DeviceHex, hs.Hello.TokenSeen)
		if hs.Hello.TokenSeen {
			hs.token, _ = hex.DecodeString(hs.Hello.Token)
			if m, err := newMiio(hs.Hello.IP, hs.token); err != nil {
				hs.InfoErr = err.Error()
			} else if res, err := m.call("miIO.info", nil); err != nil {
				hs.InfoErr = err.Error()
				hs.Info = res
			} else {
				hs.Info = res
			}
			logf("miIO.info: %s %s", string(redactJSON(hs.Info)), hs.InfoErr)
		}
	}
	hs.TCP55443 = tcpOpen(hs.Gateway, 55443)
	if ys := yeeDiscover(&net.UDPAddr{IP: net.ParseIP(hs.Gateway), Port: 1982}, 3*time.Second); len(ys) > 0 {
		hs.Yeelight1982 = ys[0].Headers
	}
	logf("hotspot: tcp 55443 open=%v, 1982 discovery reply=%v", hs.TCP55443, hs.Yeelight1982 != nil)
	_ = ctx
}

func provision(hs *Hotspot, ssid, password string) *Provision {
	p := &Provision{}
	params := map[string]any{"ssid": ssid, "passwd": password, "uid": 0}
	if *flagExtra != "" {
		extra := map[string]any{}
		if err := json.Unmarshal([]byte(*flagExtra), &extra); err != nil {
			p.Err = "bad -provision-extra: " + err.Error()
			return p
		}
		for k, v := range extra {
			params[k] = v
		}
	}
	p.Sent = map[string]any{}
	for k, v := range params {
		p.Sent[k] = v
	}
	p.Sent["passwd"] = "…redacted"
	m, err := newMiio(hs.Hello.IP, hs.token)
	if err != nil {
		p.Err = err.Error()
		return p
	}
	if res, err := m.call("get_prop", []string{"power", "bright", "ct"}); err != nil {
		p.APGetPropErr, p.APGetProp = err.Error(), res
	} else {
		p.APGetProp = res
	}
	logf("on hotspot, miIO get_prop: %s %s", string(p.APGetProp), p.APGetPropErr)
	if *flagLANControl {
		res, err := m.call("set_ps", []string{"cfg_lan_ctrl", "1"})
		p.APLanCtrl = res
		if err != nil {
			p.APLanCtrlErr = err.Error()
		}
		logf("on hotspot, set_ps cfg_lan_ctrl=1: %s %s", string(res), p.APLanCtrlErr)
	}
	res, err := m.call("miIO.config_router", params)
	p.Reply = res
	if err != nil {
		p.Err = err.Error()
	}
	logf("config_router reply: %s %s", string(res), p.Err)
	return p
}

func afterProvision(ctx context.Context, hs *Hotspot) {
	p := rep.Provision
	logf("waiting up to %s for device %d on the home LAN...", *flagBackHome, hs.Hello.DeviceID)
	t := time.Now()
	for time.Since(t) < *flagBackHome && ctx.Err() == nil {
		for _, h := range miioHellos([]string{"255.255.255.255"}, 3*time.Second) {
			if h.DeviceID == hs.Hello.DeviceID {
				p.LANIP = h.IP
			}
		}
		if p.LANIP != "" {
			break
		}
		sleep(ctx, 2*time.Second)
	}
	if p.LANIP == "" {
		logf("device did not appear on the home LAN")
		return
	}
	p.SeenOnLANS = time.Since(t).Seconds()
	logf("device is on the home LAN at %s after %.0fs", p.LANIP, p.SeenOnLANS)

	p.AfterOnLAN = checkDevice(ctx, p.LANIP, hs.token, 60*time.Second)
}

// checkDevice retries the token and the LAN protocol for up to wait (a device
// that has just joined may still be starting its services), then turns LAN
// control on through miIO if the token works and LAN control is still off.
func checkDevice(ctx context.Context, ip string, token []byte, wait time.Duration) *Check {
	c := &Check{IP: ip}
	if hs := miioHellos([]string{ip}, 3*time.Second); len(hs) > 0 {
		h := hs[0]
		c.Hello = &h
		if h.Token != "" {
			h.Token = h.Token[:4] + "…redacted"
		}
	}
	lanOn := func() bool {
		return len(yeeDiscover(&net.UDPAddr{IP: net.ParseIP(ip), Port: 1982}, 2*time.Second)) > 0 || tcpOpen(ip, 55443)
	}
	t := time.Now()
	for ctx.Err() == nil {
		if !c.TokenOK {
			c.TokenTries++
			m, err := newMiio(ip, token)
			if err == nil {
				var res json.RawMessage
				if res, err = m.call("miIO.info", nil); err == nil {
					c.TokenOK, c.Info, c.TokenErr = true, res, ""
					c.TokenOKAtS = time.Since(t).Seconds()
					c.MiioProp, _ = m.call("get_prop", []string{"power", "bright", "ct"})
				}
			}
			if err != nil {
				c.TokenErr = err.Error()
			}
		}
		if !c.LANOn && lanOn() {
			c.LANOn, c.LANOnAtS = true, time.Since(t).Seconds()
		}
		if (c.TokenOK && c.LANOn) || time.Since(t) > wait {
			break
		}
		sleep(ctx, 3*time.Second)
	}
	logf("%s: token ok=%v (tries %d, %s) lan control on=%v; miio get_prop %s", ip, c.TokenOK, c.TokenTries, c.TokenErr, c.LANOn, string(c.MiioProp))
	if !c.LANOn && c.TokenOK && *flagLANControl {
		m, err := newMiio(ip, token)
		if err == nil {
			c.EnableReply, err = m.call("set_ps", []string{"cfg_lan_ctrl", "1"})
		}
		if err != nil {
			c.EnableErr = err.Error()
		}
		sleep(ctx, 3*time.Second)
		after := lanOn()
		c.LANAfter = &after
		c.LANOn = after
		logf("set_ps cfg_lan_ctrl=1 on the LAN: %s %s; LAN control now on: %v", string(c.EnableReply), c.EnableErr, after)
	}
	if c.LANOn {
		c.LANProps, _ = yeeGetProp(ip)
		logf("LAN get_prop: %v", c.LANProps)
	}
	return c
}

// ---------------------------------------------------------------- home network

func homeInfo() (*HomeInfo, error) {
	h := &HomeInfo{NMVersion: sh("nmcli", "--version")}
	out, err := run(10*time.Second, "nmcli", "-t", "-f", "NAME,TYPE,DEVICE", "connection", "show", "--active")
	if err != nil {
		return nil, fmt.Errorf("nmcli: %w (is NetworkManager running?)", err)
	}
	for _, line := range strings.Split(out, "\n") {
		f := splitNM(line)
		if len(f) == 3 && f[1] == "802-11-wireless" && (*flagHome == "" || f[0] == *flagHome) {
			h.Profile, h.Device = f[0], f[2]
			break
		}
	}
	if h.Profile == "" {
		return nil, errors.New("no active Wi-Fi connection")
	}
	h.SSID = strings.TrimSpace(sh("nmcli", "-g", "802-11-wireless.ssid", "connection", "show", "id", h.Profile))
	h.Gateway = strings.TrimSpace(sh("nmcli", "-g", "IP4.GATEWAY", "device", "show", h.Device))
	return h, nil
}

// ---------------------------------------------------------------- helpers

func run(timeout time.Duration, name string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	out, err := exec.CommandContext(ctx, name, args...).CombinedOutput()
	if err != nil {
		return string(out), fmt.Errorf("%s %s: %v: %s", name, strings.Join(args, " "), err, strings.TrimSpace(string(out)))
	}
	return string(out), nil
}

func sh(name string, args ...string) string {
	out, _ := run(10*time.Second, name, args...)
	return strings.TrimSpace(out)
}

func readFile(p string) string { b, _ := os.ReadFile(p); return string(b) }

func firstMatch(s, re string) string {
	if m := regexp.MustCompile(re).FindStringSubmatch(s); len(m) > 1 {
		return m[1]
	}
	return ""
}

// splitNM splits an `nmcli -t` line on unescaped colons.
func splitNM(line string) []string {
	var out []string
	var cur strings.Builder
	for i := 0; i < len(line); i++ {
		switch {
		case line[i] == '\\' && i+1 < len(line):
			i++
			cur.WriteByte(line[i])
		case line[i] == ':':
			out = append(out, cur.String())
			cur.Reset()
		default:
			cur.WriteByte(line[i])
		}
	}
	return append(out, cur.String())
}

func unescapeNM(line string) string { return strings.Join(splitNM(line), ":") }

func tcpOpen(ip string, port int) bool {
	c, err := net.DialTimeout("tcp", net.JoinHostPort(ip, strconv.Itoa(port)), 2*time.Second)
	if err != nil {
		return false
	}
	c.Close()
	return true
}

func ping(ip string) bool {
	if ip == "" {
		return false
	}
	for i := 0; i < 10; i++ {
		if _, err := run(3*time.Second, "ping", "-c1", "-W2", ip); err == nil {
			return true
		}
		time.Sleep(2 * time.Second)
	}
	return false
}

func readSecret(prompt string) (string, error) {
	tty, err := os.OpenFile("/dev/tty", os.O_RDWR, 0)
	if err != nil {
		return "", err
	}
	defer tty.Close()
	fmt.Fprint(tty, prompt)
	stty := func(arg string) {
		c := exec.Command("stty", arg)
		c.Stdin = tty
		_ = c.Run()
	}
	stty("-echo")
	defer func() { stty("echo"); fmt.Fprintln(tty) }()
	line, err := bufio.NewReader(tty).ReadString('\n')
	return strings.TrimRight(line, "\r\n"), err
}

func sleep(ctx context.Context, d time.Duration) {
	select {
	case <-ctx.Done():
	case <-time.After(d):
	}
}

func contains(s []string, v string) bool {
	for _, x := range s {
		if x == v {
			return true
		}
	}
	return false
}
