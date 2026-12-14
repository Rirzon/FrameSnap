package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	_ "image/png"
	"io"
	"net"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"
)

const maxMessage = 128 << 20

type settings struct {
	Host      string `json:"host"`
	Port      int    `json:"port"`
	Source    string `json:"source"`
	Protected []byte `json:"password_protected,omitempty"`
}
type envelope struct {
	Op int             `json:"op"`
	D  json.RawMessage `json:"d"`
}
type ws struct {
	c net.Conn
	r *bufio.Reader
}

func auth(password, salt, challenge string) string {
	h := sha256.Sum256([]byte(password + salt))
	h2 := sha256.Sum256([]byte(base64.StdEncoding.EncodeToString(h[:]) + challenge))
	return base64.StdEncoding.EncodeToString(h2[:])
}
func allowedIP(ip net.IP) bool { return ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() }
func dialOBS(host string, port int) (*ws, error) {
	host = strings.TrimSpace(strings.Trim(host, "[]"))
	if host == "" || port < 1 || port > 65535 || strings.ContainsAny(host, "/\\?#@ \r\n\t") {
		return nil, errors.New("Enter a valid local OBS host and port.")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	ips, e := net.DefaultResolver.LookupIPAddr(ctx, host)
	if e != nil {
		return nil, fmt.Errorf("Resolve OBS host: %w", e)
	}
	var c net.Conn
	for _, ip := range ips {
		if !allowedIP(ip.IP) {
			continue
		}
		addr := ip.IP.String()
		if ip.Zone != "" {
			addr += "%" + ip.Zone
		}
		c, e = (&net.Dialer{}).DialContext(ctx, "tcp", net.JoinHostPort(addr, strconv.Itoa(port)))
		if e == nil {
			break
		}
	}
	if c == nil {
		return nil, errors.New("Cannot connect to OBS. Use a reachable private LAN address or localhost.")
	}
	ok := false
	defer func() {
		if !ok {
			c.Close()
		}
	}()
	c.SetDeadline(time.Now().Add(5 * time.Second))
	var key [16]byte
	if _, e = rand.Read(key[:]); e != nil {
		return nil, e
	}
	k := base64.StdEncoding.EncodeToString(key[:])
	address := net.JoinHostPort(host, strconv.Itoa(port))
	if _, e = fmt.Fprintf(c, "GET / HTTP/1.1\r\nHost: %s\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Key: %s\r\nSec-WebSocket-Version: 13\r\nSec-WebSocket-Protocol: obswebsocket.json\r\n\r\n", address, k); e != nil {
		return nil, e
	}
	r := bufio.NewReader(c)
	res, e := http.ReadResponse(r, &http.Request{Method: "GET"})
	if e != nil {
		return nil, e
	}
	want := sha1.Sum([]byte(k + "258EAFA5-E914-47DA-95CA-C5AB0DC85B11"))
	if res.StatusCode != 101 || !strings.EqualFold(res.Header.Get("Upgrade"), "websocket") || res.Header.Get("Sec-WebSocket-Accept") != base64.StdEncoding.EncodeToString(want[:]) || res.Header.Get("Sec-WebSocket-Protocol") != "obswebsocket.json" {
		return nil, errors.New("OBS WebSocket handshake failed.")
	}
	ok = true
	return &ws{c, r}, nil
}
func (w *ws) frame(op byte, p []byte) error {
	var mask [4]byte
	if _, e := rand.Read(mask[:]); e != nil {
		return e
	}
	b := []byte{0x80 | op}
	n := len(p)
	switch {
	case n < 126:
		b = append(b, 0x80|byte(n))
	case n <= 65535:
		b = append(b, 0xfe, byte(n>>8), byte(n))
	default:
		b = append(b, 0xff)
		b = binary.BigEndian.AppendUint64(b, uint64(n))
	}
	b = append(b, mask[:]...)
	for i, v := range p {
		b = append(b, v^mask[i%4])
	}
	_, e := io.Copy(w.c, bytes.NewReader(b))
	return e
}
func (w *ws) send(op int, data any) error {
	b, e := json.Marshal(map[string]any{"op": op, "d": data})
	if e != nil {
		return e
	}
	w.c.SetWriteDeadline(time.Now().Add(12 * time.Second))
	return w.frame(1, b)
}
func (w *ws) receive() (envelope, error) {
	var result envelope
	w.c.SetReadDeadline(time.Now().Add(15 * time.Second))
	var out []byte
	started := false
	for {
		var h [2]byte
		if _, e := io.ReadFull(w.r, h[:]); e != nil {
			return result, e
		}
		fin := h[0]&128 != 0
		op := h[0] & 15
		if h[0]&0x70 != 0 || h[1]&128 != 0 {
			return result, errors.New("Invalid OBS WebSocket frame.")
		}
		n := uint64(h[1] & 127)
		if n == 126 {
			var v uint16
			if e := binary.Read(w.r, binary.BigEndian, &v); e != nil {
				return result, e
			}
			n = uint64(v)
		} else if n == 127 {
			if e := binary.Read(w.r, binary.BigEndian, &n); e != nil {
				return result, e
			}
		}
		if n > maxMessage || uint64(len(out))+n > maxMessage {
			return result, errors.New("OBS response exceeds the image size limit.")
		}
		if op >= 8 && (!fin || n > 125) {
			return result, errors.New("Invalid WebSocket control frame.")
		}
		p := make([]byte, int(n))
		if _, e := io.ReadFull(w.r, p); e != nil {
			return result, e
		}
		switch op {
		case 8:
			return result, errors.New("OBS closed the connection. Check the WebSocket password and port.")
		case 9:
			w.c.SetWriteDeadline(time.Now().Add(5 * time.Second))
			if e := w.frame(10, p); e != nil {
				return result, e
			}
			continue
		case 10:
			continue
		case 1:
			if started {
				return result, errors.New("Unexpected WebSocket message.")
			}
			started = true
		case 0:
			if !started {
				return result, errors.New("Unexpected WebSocket continuation.")
			}
		default:
			return result, errors.New("Unexpected WebSocket message type.")
		}
		out = append(out, p...)
		if fin {
			e := json.Unmarshal(out, &result)
			return result, e
		}
	}
}
func connect(s settings, password string) (*ws, error) {
	w, e := dialOBS(s.Host, s.Port)
	if e != nil {
		return nil, e
	}
	ok := false
	defer func() {
		if !ok {
			w.c.Close()
		}
	}()
	h, e := w.receive()
	if e != nil {
		return nil, e
	}
	if h.Op != 0 {
		return nil, errors.New("OBS WebSocket v5 is required.")
	}
	var hello struct {
		Authentication *struct{ Salt, Challenge string }
	}
	if e = json.Unmarshal(h.D, &hello); e != nil {
		return nil, e
	}
	id := map[string]any{"rpcVersion": 1, "eventSubscriptions": 0}
	if hello.Authentication != nil {
		id["authentication"] = auth(password, hello.Authentication.Salt, hello.Authentication.Challenge)
	}
	if e = w.send(1, id); e != nil {
		return nil, e
	}
	h, e = w.receive()
	if e != nil {
		return nil, e
	}
	if h.Op != 2 {
		return nil, errors.New("OBS authentication failed.")
	}
	ok = true
	return w, nil
}
func (w *ws) request(kind string, data any, out any) error {
	var b [16]byte
	if _, e := rand.Read(b[:]); e != nil {
		return e
	}
	id := fmt.Sprintf("%x", b)
	if e := w.send(6, map[string]any{"requestType": kind, "requestId": id, "requestData": data}); e != nil {
		return e
	}
	for i := 0; i < 32; i++ {
		h, e := w.receive()
		if e != nil {
			return e
		}
		if h.Op != 7 {
			continue
		}
		var r struct {
			RequestID     string `json:"requestId"`
			RequestStatus struct {
				Result  bool
				Code    int
				Comment string
			}
			ResponseData json.RawMessage
		}
		if e = json.Unmarshal(h.D, &r); e != nil {
			return e
		}
		if r.RequestID != id {
			continue
		}
		if !r.RequestStatus.Result {
			return fmt.Errorf("%s: %s (code %d)", kind, r.RequestStatus.Comment, r.RequestStatus.Code)
		}
		return json.Unmarshal(r.ResponseData, out)
	}
	return errors.New("No matching OBS response.")
}
func audioOnlyKind(kind string) bool {
	kind = strings.ToLower(strings.TrimSpace(kind))
	if i := strings.LastIndex(kind, "_v"); i >= 0 && i+2 < len(kind) {
		version := kind[i+2:]
		if strings.Trim(version, "0123456789") == "" {
			kind = kind[:i]
		}
	}
	switch kind {
	case "wasapi_input_capture", "wasapi_output_capture", "wasapi_process_output_capture",
		"coreaudio_input_capture", "coreaudio_output_capture", "sck_audio_capture",
		"pulse_input_capture", "pulse_output_capture", "alsa_input_capture", "jack_output_capture",
		"pipewire-audio-input-capture", "pipewire-audio-output-capture", "asio_input_capture":
		return true
	}
	return false
}
func chooseSource(names []string, previous string) string {
	for _, name := range names {
		if name == previous {
			return name
		}
	}
	if len(names) > 0 {
		return names[0]
	}
	return ""
}
func sources(s settings, password string) ([]string, error) {
	w, e := connect(s, password)
	if e != nil {
		return nil, e
	}
	defer w.c.Close()
	var r struct {
		Inputs []struct{ InputName, InputKind, UnversionedInputKind string }
	}
	if e = w.request("GetInputList", map[string]any{}, &r); e != nil {
		return nil, e
	}
	sort.SliceStable(r.Inputs, func(i, j int) bool {
		a, b := r.Inputs[i], r.Inputs[j]
		if (a.InputKind == "dshow_input") != (b.InputKind == "dshow_input") {
			return a.InputKind == "dshow_input"
		}
		return strings.ToLower(a.InputName) < strings.ToLower(b.InputName)
	})
	var names []string
	seen := map[string]bool{}
	for _, v := range r.Inputs {
		if v.InputName != "" && !seen[v.InputName] && !audioOnlyKind(v.InputKind) && !audioOnlyKind(v.UnversionedInputKind) {
			names = append(names, v.InputName)
			seen[v.InputName] = true
		}
	}
	var scenes struct{ Scenes []struct{ SceneName string } }
	if w.request("GetSceneList", map[string]any{}, &scenes) == nil {
		for _, v := range scenes.Scenes {
			if v.SceneName != "" && !seen[v.SceneName] {
				names = append(names, v.SceneName)
				seen[v.SceneName] = true
			}
		}
	}
	return names, nil
}
func screenshot(s settings, password string) (image.Image, error) {
	if strings.TrimSpace(s.Source) == "" {
		return nil, errors.New("Choose an OBS source.")
	}
	w, e := connect(s, password)
	if e != nil {
		return nil, e
	}
	defer w.c.Close()
	var r struct{ ImageData string }
	if e = w.request("GetSourceScreenshot", map[string]any{"sourceName": s.Source, "imageFormat": "png"}, &r); e != nil {
		return nil, e
	}
	prefix := "data:image/png;base64,"
	if !strings.HasPrefix(r.ImageData, prefix) {
		return nil, errors.New("OBS did not return a PNG image.")
	}
	raw, e := base64.StdEncoding.DecodeString(strings.TrimPrefix(r.ImageData, prefix))
	if e != nil {
		return nil, e
	}
	cfg, _, e := image.DecodeConfig(bytes.NewReader(raw))
	if e != nil {
		return nil, e
	}
	if cfg.Width < 1 || cfg.Height < 1 || int64(cfg.Width)*int64(cfg.Height) > 40000000 {
		return nil, errors.New("Source image dimensions exceed the supported limit.")
	}
	img, _, e := image.Decode(bytes.NewReader(raw))
	return img, e
}
