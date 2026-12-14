package main

import (
	"bufio"
	"bytes"
	"crypto/sha1"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"image"
	imgcolor "image/color"
	"image/png"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"
)

func serverFrame(w io.Writer, op byte, fin bool, b []byte) error {
	h := []byte{op}
	if fin {
		h[0] |= 128
	}
	if len(b) < 126 {
		h = append(h, byte(len(b)))
	} else if len(b) < 65536 {
		h = append(h, 126, byte(len(b)>>8), byte(len(b)))
	} else {
		h = append(h, 127)
		h = binary.BigEndian.AppendUint64(h, uint64(len(b)))
	}
	_, e := w.Write(append(h, b...))
	return e
}
func serverJSON(w io.Writer, op int, d any) error {
	b, _ := json.Marshal(map[string]any{"op": op, "d": d})
	return serverFrame(w, 1, true, b)
}
func readClient(r *bufio.Reader) (envelope, error) {
	var e envelope
	var h [2]byte
	if _, x := io.ReadFull(r, h[:]); x != nil {
		return e, x
	}
	if h[1]&128 == 0 {
		return e, fmt.Errorf("client frame must be masked")
	}
	n := uint64(h[1] & 127)
	if n == 126 {
		var v uint16
		if x := binary.Read(r, binary.BigEndian, &v); x != nil {
			return e, x
		}
		n = uint64(v)
	} else if n == 127 {
		if x := binary.Read(r, binary.BigEndian, &n); x != nil {
			return e, x
		}
	}
	if n > maxMessage {
		return e, fmt.Errorf("oversize")
	}
	var key [4]byte
	if _, x := io.ReadFull(r, key[:]); x != nil {
		return e, x
	}
	b := make([]byte, n)
	if _, x := io.ReadFull(r, b); x != nil {
		return e, x
	}
	for i := range b {
		b[i] ^= key[i%4]
	}
	if h[0]&15 == 10 {
		return envelope{Op: 10}, nil
	}
	err := json.Unmarshal(b, &e)
	return e, err
}
func fixture(t *testing.T, fail bool) settings {
	t.Helper()
	listener, e := net.Listen("tcp", "127.0.0.1:0")
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { listener.Close() })
	done := make(chan error, 1)
	go func() {
		c, e := listener.Accept()
		if e != nil {
			done <- e
			return
		}
		defer c.Close()
		c.SetDeadline(time.Now().Add(5 * time.Second))
		r := bufio.NewReader(c)
		req, e := http.ReadRequest(r)
		if e != nil {
			done <- e
			return
		}
		key := sha1.Sum([]byte(req.Header.Get("Sec-WebSocket-Key") + "258EAFA5-E914-47DA-95CA-C5AB0DC85B11"))
		fmt.Fprintf(c, "HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Accept: %s\r\nSec-WebSocket-Protocol: obswebsocket.json\r\n\r\n", base64.StdEncoding.EncodeToString(key[:]))
		serverJSON(c, 0, map[string]any{"rpcVersion": 1, "authentication": map[string]string{"salt": "salt", "challenge": "challenge"}})
		id, e := readClient(r)
		if e != nil {
			done <- e
			return
		}
		var identification struct{ Authentication string }
		json.Unmarshal(id.D, &identification)
		if id.Op != 1 || identification.Authentication != auth("test-password", "salt", "challenge") {
			serverFrame(c, 8, true, []byte{0x0f, 0xae})
			done <- fmt.Errorf("wrong authentication")
			return
		}
		serverJSON(c, 2, map[string]int{"negotiatedRpcVersion": 1})
		for {
			q, e := readClient(r)
			if e == io.EOF || strings.Contains(fmt.Sprint(e), "closed") {
				done <- nil
				return
			}
			if e != nil {
				done <- e
				return
			}
			var request struct {
				RequestID, RequestType string
				RequestData            map[string]any
			}
			json.Unmarshal(q.D, &request)
			var data any
			switch request.RequestType {
			case "GetInputList":
				data = map[string]any{"inputs": []map[string]string{{"inputName": "Browser", "inputKind": "browser_source"}, {"inputName": "HD60 X", "inputKind": "dshow_input"}, {"inputName": "Broadcast Stream Mix", "inputKind": "wasapi_input_capture"}, {"inputName": "Desktop Audio", "inputKind": "wasapi_output_capture"}, {"inputName": "App Audio", "inputKind": "wasapi_process_output_capture_v2"}, {"inputName": "Other Audio", "inputKind": "custom_alias", "unversionedInputKind": "wasapi_input_capture"}, {"inputName": "PC", "inputKind": "monitor_capture"}, {"inputName": "Media", "inputKind": "ffmpeg_source"}, {"inputName": "Plugin Video", "inputKind": "custom_video"}}}
			case "GetSceneList":
				data = map[string]any{"scenes": []map[string]string{{"sceneName": "Main"}}}
			case "GetSourceScreenshot":
				if request.RequestData["sourceName"] != "HD60 X" || request.RequestData["imageFormat"] != "png" {
					done <- fmt.Errorf("incorrect request")
					return
				}
				im := image.NewRGBA(image.Rect(0, 0, 3, 2))
				im.Set(1, 1, imgcolor.RGBA{R: 255, A: 255})
				var b bytes.Buffer
				png.Encode(&b, im)
				data = map[string]string{"imageData": "data:image/png;base64," + base64.StdEncoding.EncodeToString(b.Bytes())}
			default:
				done <- fmt.Errorf("unknown request")
				return
			}
			res := map[string]any{"requestId": request.RequestID, "requestStatus": map[string]any{"result": !fail, "code": 100, "comment": "test rejection"}, "responseData": data}
			payload, _ := json.Marshal(map[string]any{"op": 7, "d": res})
			half := len(payload) / 2
			serverFrame(c, 1, false, payload[:half])
			serverFrame(c, 9, true, []byte("ping"))
			serverFrame(c, 0, true, payload[half:])
			pong, e := readClient(r)
			if e != nil || pong.Op != 10 {
				done <- fmt.Errorf("missing pong: %v", e)
				return
			}
		}
	}()
	t.Cleanup(func() {
		select {
		case e := <-done:
			if e != nil {
				t.Error(e)
			}
		case <-time.After(6 * time.Second):
			t.Error("server did not finish")
		}
	})
	_, port, _ := net.SplitHostPort(listener.Addr().String())
	n, _ := strconv.Atoi(port)
	return settings{Host: "127.0.0.1", Port: n, Source: "HD60 X"}
}
func TestAuth(t *testing.T) {
	got := auth("supersecretpassword", "lM1GncleQOaCu9lT1yeUZhFYnqhsLLP1G5lAGo3ixaI=", "+IxH4CnCiqpX1rM9scsNynZzbOe4KhDeYcTNS3PDaeY=")
	if got != "1Ct943GAT+6YQUUX47Ia/ncufilbe6+oD6lY+5kaCu4=" {
		t.Fatal(got)
	}
}
func TestScreenshot(t *testing.T) {
	s := fixture(t, false)
	im, e := screenshot(s, "test-password")
	if e != nil {
		t.Fatal(e)
	}
	if im.Bounds().Dx() != 3 || im.Bounds().Dy() != 2 {
		t.Fatal(im.Bounds())
	}
	r, _, _, _ := im.At(1, 1).RGBA()
	if r != 65535 {
		t.Fatal(r)
	}
}
func TestSources(t *testing.T) {
	s := fixture(t, false)
	v, e := sources(s, "test-password")
	if e != nil {
		t.Fatal(e)
	}
	if strings.Join(v, ",") != "HD60 X,Browser,Media,PC,Plugin Video,Main" {
		t.Fatal(v)
	}
}
func TestRequestFailure(t *testing.T) {
	s := fixture(t, true)
	_, e := screenshot(s, "test-password")
	if e == nil || !strings.Contains(e.Error(), "test rejection") {
		t.Fatal(e)
	}
}
func TestAddressPolicy(t *testing.T) {
	for _, v := range []string{"127.0.0.1", "192.168.1.5", "10.0.0.1", "::1", "fd00::1"} {
		if !allowedIP(net.ParseIP(v)) {
			t.Fatal(v)
		}
	}
	for _, v := range []string{"8.8.8.8", "1.1.1.1", "2001:4860:4860::8888"} {
		if allowedIP(net.ParseIP(v)) {
			t.Fatal(v)
		}
	}
}

func TestAudioOnlyKind(t *testing.T) {
	for _, kind := range []string{"wasapi_input_capture", "wasapi_output_capture", "wasapi_process_output_capture_v12", "pulse_input_capture", "coreaudio_output_capture", "sck_audio_capture"} {
		if !audioOnlyKind(kind) {
			t.Errorf("audio kind retained: %s", kind)
		}
	}
	for _, kind := range []string{"dshow_input", "monitor_capture", "ffmpeg_source", "browser_source", "custom_video", ""} {
		if audioOnlyKind(kind) {
			t.Errorf("capture kind removed: %s", kind)
		}
	}
}
func TestChooseSource(t *testing.T) {
	names := []string{"HD60 X", "PC", "Scene"}
	if chooseSource(names, "PC") != "PC" || chooseSource(names, "Audio") != "HD60 X" || chooseSource(nil, "Audio") != "" {
		t.Fatal("incorrect source selection")
	}
}
