package wb

import (
	"bufio"
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"time"
)

type wbipcDiscovery struct {
	Endpoint string `json:"endpoint"`
	Ticket   string `json:"ticket"`
}

func readWbipcDiscovery() (*wbipcDiscovery, error) {
	p := WbipcDiscoveryPath()
	if p == "" {
		return nil, fmt.Errorf("WorkBuddy 桌面端未运行")
	}
	data, err := os.ReadFile(p)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, fmt.Errorf("WorkBuddy 桌面端未运行")
		}
		return nil, fmt.Errorf("读取 WBIPC endpoint.json 失败: %w", err)
	}
	var d wbipcDiscovery
	if err := json.Unmarshal(data, &d); err != nil {
		return nil, fmt.Errorf("解析 WBIPC endpoint.json 失败: %w", err)
	}
	return &d, nil
}

func encodeTranscript(role string, protocol int, endpoint, clientNonce, serverNonce string) []byte {
	domain := "wbipc-c"
	if role == "server" {
		domain = "wbipc-s"
	}
	parts := []string{domain, fmt.Sprintf("%d", protocol), endpoint, clientNonce, serverNonce}
	var buf bytes.Buffer
	var lenBuf [4]byte
	for _, p := range parts {
		b := []byte(p)
		binary.BigEndian.PutUint32(lenBuf[:], uint32(len(b)))
		buf.Write(lenBuf[:])
		buf.Write(b)
	}
	return buf.Bytes()
}

func computeProof(ticket, role, endpoint, clientNonce, serverNonce string) string {
	mac := hmac.New(sha256.New, []byte(ticket))
	mac.Write(encodeTranscript(role, ProtocolVersion, endpoint, clientNonce, serverNonce))
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

func ticketIDOf(ticket string) string {
	sum := sha256.Sum256([]byte(ticket))
	return hex.EncodeToString(sum[:])[:16]
}

type wbipcResponse struct {
	Status  int
	Body    []byte
	RawText string
}

func callWBIPC(ctx context.Context, method, apiPath string, headers map[string]string, body any, timeout time.Duration) (*wbipcResponse, error) {
	disc, err := readWbipcDiscovery()
	if err != nil {
		return nil, err
	}
	if timeout <= 0 {
		timeout = 15 * time.Second
	}
	reqCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	conn, err := dialWBIPC(reqCtx, disc.Endpoint)
	if err != nil {
		return nil, fmt.Errorf("连接 WorkBuddy 套接字失败: %w", err)
	}
	defer conn.Close()

	go func() {
		<-reqCtx.Done()
		_ = conn.Close()
	}()

	var nonceBytes [16]byte
	_, _ = rand.Read(nonceBytes[:])
	clientNonce := base64.RawURLEncoding.EncodeToString(nonceBytes[:])

	sendFrame := func(v any) error {
		b, err := json.Marshal(v)
		if err != nil {
			return err
		}
		b = append(b, '\n')
		_, err = conn.Write(b)
		return err
	}

	if err := sendFrame(map[string]any{
		"type":         "session_hello",
		"protocol_min": ProtocolVersion,
		"protocol_max": ProtocolVersion,
		"client_nonce": clientNonce,
		"ticket_id":    ticketIDOf(disc.Ticket),
		"client":       map[string]any{"kind": "cli", "id": "workbuddy-cli"},
	}); err != nil {
		return nil, err
	}

	scanner := bufio.NewScanner(conn)
	scanner.Buffer(make([]byte, 64*1024), 16*1024*1024)
	for scanner.Scan() {
		line := scanner.Bytes()
		if len(bytes.TrimSpace(line)) == 0 {
			continue
		}
		var frame struct {
			Type        string `json:"type"`
			ServerNonce string `json:"server_nonce"`
			ID          *int   `json:"id"`
			Error       *struct {
				Message string `json:"message"`
			} `json:"error"`
			Result *struct {
				Channel string `json:"channel"`
				Status  int    `json:"status"`
				BodyB64 string `json:"body_b64"`
			} `json:"result"`
		}
		if err := json.Unmarshal(line, &frame); err != nil {
			continue
		}
		switch frame.Type {
		case "session_challenge":
			if err := sendFrame(map[string]any{
				"type":         "session_prove",
				"client_proof": computeProof(disc.Ticket, "client", disc.Endpoint, clientNonce, frame.ServerNonce),
			}); err != nil {
				return nil, err
			}
			continue
		case "session_hello_ack":
			if err := sendFrame(map[string]any{
				"jsonrpc": "2.0",
				"id":      1,
				"method":  "broker/GetPipe",
				"params":  map[string]any{"pipe": "wb.request"},
			}); err != nil {
				return nil, err
			}
			continue
		}
		if frame.ID == nil {
			continue
		}
		if *frame.ID == 1 {
			if frame.Error != nil {
				return nil, fmt.Errorf("GetPipe 错误: %s", frame.Error.Message)
			}
			channel := ""
			if frame.Result != nil {
				channel = frame.Result.Channel
			}
			params := map[string]any{
				"method":  method,
				"path":    apiPath,
				"headers": headers,
			}
			if body != nil && method != "GET" && method != "HEAD" {
				raw, err := json.Marshal(body)
				if err != nil {
					return nil, err
				}
				params["body_b64"] = base64.StdEncoding.EncodeToString(raw)
			}
			if err := sendFrame(map[string]any{
				"jsonrpc": "2.0",
				"id":      2,
				"method":  channel + "/http.fetch",
				"mode":    "call",
				"params":  params,
			}); err != nil {
				return nil, err
			}
		} else if *frame.ID == 2 {
			if frame.Error != nil {
				return nil, fmt.Errorf("%s", frame.Error.Message)
			}
			status := 200
			var decoded []byte
			if frame.Result != nil {
				if frame.Result.Status != 0 {
					status = frame.Result.Status
				}
				if frame.Result.BodyB64 != "" {
					decoded, _ = base64.StdEncoding.DecodeString(frame.Result.BodyB64)
				}
			}
			return &wbipcResponse{
				Status:  status,
				Body:    decoded,
				RawText: string(decoded),
			}, nil
		}
	}
	if reqCtx.Err() != nil {
		return nil, fmt.Errorf("WBIPC 请求超时: %w", reqCtx.Err())
	}
	if err := scanner.Err(); err != nil {
		return nil, err
	}
	return nil, fmt.Errorf("WBIPC 连接意外断开")
}

func FetchIPCAPI(ctx context.Context, method, apiPath string, body any) (json.RawMessage, error) {
	headers := map[string]string{"accept": "application/json"}
	if body != nil && method != "GET" && method != "HEAD" {
		headers["content-type"] = "application/json"
	}
	res, err := callWBIPC(ctx, method, apiPath, headers, body, 15*time.Second)
	if err != nil {
		return nil, err
	}
	if res.Status >= 400 {
		var parsed map[string]any
		msg := res.RawText
		if json.Unmarshal(res.Body, &parsed) == nil {
			if m := extractMsg(parsed); m != "" {
				msg = m
			}
		}
		return nil, fmt.Errorf("HTTP %d: %s", res.Status, msg)
	}
	var wrapper struct {
		Data json.RawMessage `json:"data"`
	}
	if json.Unmarshal(res.Body, &wrapper) == nil && len(wrapper.Data) > 0 && string(wrapper.Data) != "null" {
		return wrapper.Data, nil
	}
	return res.Body, nil
}
