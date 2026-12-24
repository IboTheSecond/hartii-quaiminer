// Package desktransport is a read-only HTTP transport. Chain identity, ABI
// validation and block pinning belong to the caller's verified Desk reader.
package desktransport

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/netip"
	"net/url"
	"sync/atomic"
	"time"
)

type Client struct {
	endpoint string
	http     *http.Client
	seq      atomic.Uint64
}

var errInvalid = errors.New("invalid or incomplete RPC response")

func New(endpoint string, localDev bool) (*Client, error) {
	u, err := url.Parse(endpoint)
	if err != nil || u.Hostname() == "" || u.User != nil || u.Fragment != "" || u.Opaque != "" {
		return nil, errors.New("invalid RPC URL")
	}
	ip, _ := netip.ParseAddr(u.Hostname())
	if u.Scheme != "https" && !(u.Scheme == "http" && localDev && ip.IsLoopback()) {
		return nil, errors.New("HTTPS required outside explicit loopback development")
	}
	h := &http.Client{Timeout: 8 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	return &Client{endpoint: endpoint, http: h}, nil
}

// Read accepts only read methods and never returns remote error text or URLs.
func (c *Client) Read(ctx context.Context, method string, params ...any) (json.RawMessage, error) {
	switch method {
	case "quai_chainId", "quai_blockNumber", "quai_getBlockByNumber", "quai_getBlockByHash", "quai_getCode", "quai_call", "quai_getLogs", "quai_getTransactionReceipt":
	default:
		return nil, errors.New("unsupported read method")
	}
	if params == nil {
		params = []any{}
	}
	id := c.seq.Add(1)
	body, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": id, "method": method, "params": params})
	if err != nil {
		return nil, errors.New("invalid RPC parameters")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.endpoint, bytes.NewReader(body))
	if err != nil {
		return nil, errors.New("cannot construct RPC request")
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.http.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, errors.New("RPC transport failed")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, errors.New("RPC returned non-success status")
	}
	const maxReply = 2 << 20
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxReply+1))
	if err != nil || len(raw) > maxReply {
		return nil, errInvalid
	}
	return envelope(raw, id)
}
func envelope(raw []byte, id uint64) (json.RawMessage, error) {
	d := json.NewDecoder(bytes.NewReader(raw))
	if t, e := d.Token(); e != nil || t != json.Delim('{') {
		return nil, errInvalid
	}
	var version string
	var responseID uint64
	var result json.RawMessage
	seen := map[string]bool{}
	for d.More() {
		t, err := d.Token()
		k, ok := t.(string)
		if err != nil || !ok || seen[k] {
			return nil, errInvalid
		}
		seen[k] = true
		switch k {
		case "id":
			err = d.Decode(&responseID)
		case "jsonrpc":
			err = d.Decode(&version)
		case "result":
			err = d.Decode(&result)
		default:
			return nil, errInvalid
		}
		if err != nil {
			return nil, errInvalid
		}
	}
	if t, e := d.Token(); e != nil || t != json.Delim('}') {
		return nil, errInvalid
	}
	if _, e := d.Token(); e != io.EOF || version != "2.0" || responseID != id || id == 0 || len(result) == 0 || bytes.Equal(result, []byte("null")) {
		return nil, errInvalid
	}
	return result, nil
}
