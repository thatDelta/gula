package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"
)

// Endpoints / payload shapes mirror github.com/Sarvesh-K-E/FoodParkCC (src/utils/api.ts).

var baseURL = envOr("GULA_BASE", "https://vit-proodle.expertsoftsys.com")

func envOr(k, d string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return d
}

var ist = func() *time.Location {
	if l, err := time.LoadLocation("Asia/Kolkata"); err == nil {
		return l
	}
	return time.FixedZone("IST", 330*60)
}()

func nowIST() time.Time { return time.Now().In(ist) }

// dateStr formats like "02-Jan-2026" (the server's date format).
func dateStr(t time.Time) string { return t.In(ist).Format("02-Jan-2006") }

type Client struct {
	http *http.Client

	RegNo      string // login id (what the UI calls "Login ID")
	PIN        string
	InternalID string
	Name       string
}

func NewClient() *Client {
	return &Client{http: &http.Client{Timeout: 20 * time.Second}}
}

var ErrHTML = errors.New("server returned an error page")

// do sends a request and returns decoded JSON (or the raw string if not JSON).
func (c *Client) do(ctx context.Context, method, path string, body any) (any, error) {
	var rdr io.Reader
	if body != nil {
		switch b := body.(type) {
		case string:
			rdr = strings.NewReader(b)
		default:
			j, _ := json.Marshal(b)
			rdr = bytes.NewReader(j)
		}
	}
	req, err := http.NewRequestWithContext(ctx, method, baseURL+path, rdr)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/javascript, */*; q=0.01")
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, err
	}
	text := strings.TrimSpace(string(raw))
	// Proodle answers errors with HTML pages.
	if resp.StatusCode >= 300 || strings.HasPrefix(text, "<") {
		return nil, fmt.Errorf("%w (HTTP %d)", ErrHTML, resp.StatusCode)
	}
	var v any
	if err := json.Unmarshal(raw, &v); err != nil {
		return text, nil
	}
	return v, nil
}

func asStr(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return strings.TrimSpace(x)
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	case bool:
		return strconv.FormatBool(x)
	}
	return fmt.Sprint(v)
}

func asFloat(v any) float64 {
	f, _ := strconv.ParseFloat(strings.TrimSpace(asStr(v)), 64)
	return f
}

func first(m map[string]any, keys ...string) any {
	for _, k := range keys {
		if v, ok := m[k]; ok && v != nil && asStr(v) != "" {
			return v
		}
	}
	return nil
}

// Login: the "OTP" field is really the account PIN.
func (c *Client) Login(ctx context.Context, regNo, pin string) error {
	res, err := c.do(ctx, "POST", "/api/GetOTPChecking", map[string]string{"MobileNo": regNo, "OtpNo": pin})
	if err != nil {
		return err
	}
	arr, _ := res.([]any)
	if len(arr) == 0 {
		return errors.New("login failed")
	}
	m, _ := arr[0].(map[string]any)
	sts := asStr(m["OtpSts"])
	if !(strings.Contains(sts, "Success") || strings.Contains(sts, "duplicate")) {
		return errors.New("login failed (check ID / PIN)")
	}
	parts := strings.Split(sts, "|")
	if len(parts) <= 6 {
		return errors.New("login failed (unexpected response)")
	}
	c.RegNo, c.PIN, c.InternalID, c.Name = regNo, pin, parts[6], parts[5]
	return nil
}

func (c *Client) Balance(ctx context.Context) (float64, error) {
	res, err := c.do(ctx, "GET", "/api/getstudWBalinfo?rno="+c.RegNo, nil)
	if err != nil {
		return 0, err
	}
	arr, _ := res.([]any)
	if len(arr) == 0 {
		return 0, errors.New("empty balance response")
	}
	m, _ := arr[0].(map[string]any)
	if n := asStr(m["name"]); n != "" {
		c.Name = n
	}
	return asFloat(m["bal"]), nil
}

type Item struct {
	PID   string
	Name  string
	Price float64
	SKID  string
	TB    string
	SName string
	Type  string
	LDes  string
	Stock float64 // 999+ == unlimited / not tracked
}

func (i Item) InStock() bool { return i.Stock > 0 }
func (i Item) Limited() bool { return i.Stock < 999 }
func (i Item) StockLabel() string {
	switch {
	case i.Stock <= 0:
		return "OUT"
	case i.Stock >= 999:
		return "in stock"
	default:
		return fmt.Sprintf("%d left", int(i.Stock))
	}
}

func (c *Client) Menu(ctx context.Context, session string, day time.Time) ([]Item, error) {
	res, err := c.do(ctx, "POST", "/api/GetOptionMenuItems", map[string]string{
		"DocumentNo": "6", "SessionNo": session, "mobno": c.InternalID, "flg": "2", "oid": "2", "odt": dateStr(day),
	})
	if err != nil {
		return nil, err
	}
	arr, ok := res.([]any)
	if !ok {
		return nil, fmt.Errorf("unexpected menu response: %v", res)
	}
	items := make([]Item, 0, len(arr))
	for _, e := range arr {
		m, _ := e.(map[string]any)
		if m == nil {
			continue
		}
		it := Item{
			PID:   asStr(first(m, "meitid", "pid")),
			Name:  asStr(first(m, "meitdes", "ides", "dispname")),
			Price: asFloat(first(m, "retrt", "rt")),
			SKID:  asStr(m["skuid"]),
			TB:    asStr(m["tb"]),
			SName: asStr(m["odtdes"]),
			Type:  asStr(m["type"]),
			LDes:  asStr(m["dispname"]),
			Stock: 999,
		}
		if v, ok := m["StockQty"]; ok && v != nil {
			it.Stock = asFloat(v)
		}
		if it.PID != "" {
			items = append(items, it)
		}
	}
	return items, nil
}

type Line struct {
	Item Item
	Qty  int
}

// Purchase outcomes. Uncertain means money may have moved: never auto-retry.
type PurchaseError struct {
	Uncertain bool
	Err       error
}

func (e *PurchaseError) Error() string { return e.Err.Error() }

// Buy places and pays ONE order for the given line (mirrors cart.tsx handleCheckout).
func (c *Client) Buy(ctx context.Context, ln Line, day time.Time) (orderNo string, err error) {
	total := ln.Item.Price * float64(ln.Qty)
	totalStr := strconv.FormatFloat(total, 'f', 0, 64) + ".00"

	od, err := c.do(ctx, "POST", "/api/GetOrderIdDetails", map[string]string{"MobileNo": c.InternalID, "TableNo": "1"})
	if err != nil {
		return "", &PurchaseError{false, err}
	}
	arr, _ := od.([]any)
	if len(arr) == 0 {
		return "", &PurchaseError{false, errors.New("could not generate order id")}
	}
	m, _ := arr[0].(map[string]any)
	orderNo = asStr(first(m, "OrderNo", "OrderNumber"))
	if orderNo == "" {
		return "", &PurchaseError{false, errors.New("empty order id")}
	}

	it := ln.Item
	dayName := strings.ToUpper(day.In(ist).Weekday().String())
	ds := dateStr(day)
	payload := map[string]any{
		"items": []map[string]any{{
			"productId": fmt.Sprintf("%s_%s_%s", it.SKID, it.PID, it.TB),
			"quantity":  ln.Qty,
			"ides":      it.Name,
			"rt":        it.Price,
			"amt":       total,
			"tp":        orDefault(it.Type, "P"),
			"odt":       ds,
			"odtdes":    dayName,
			"tb":        it.TB,
			"pid":       it.PID,
			"dtstr":     ds,
			"ldes":      it.LDes,
			"cal":       "",
			"sname":     it.SName,
			"skid":      it.SKID,
			"flag":      1,
			"optcls":    "",
		}},
		"OrderNumber": orderNo,
		"TableNo":     "1",
		"ItemTotal":   totalStr,
		"OutLetId":    "2",
		"MobileNo":    c.InternalID,
		"RefNo":       "",
	}

	// The server has a race right after order-id creation; the official client retries the insert.
	delays := []time.Duration{250 * time.Millisecond, 1000 * time.Millisecond, 2000 * time.Millisecond, 2000 * time.Millisecond}
	inserted := false
	var lastErr error
	for _, d := range delays {
		select {
		case <-time.After(d):
		case <-ctx.Done():
			return "", &PurchaseError{false, ctx.Err()}
		}
		res, e := c.do(ctx, "POST", "/api/GetOutletListInsert", payload)
		if e != nil {
			lastErr = e
			continue
		}
		if s := asStr(res); s != "0" && s != "" {
			inserted = true
			break
		}
	}
	if !inserted {
		if lastErr == nil {
			lastErr = errors.New("insert rejected (out of stock / stall closed?)")
		}
		// An insert that errored on the network may still have landed, but nothing is paid yet.
		return "", &PurchaseError{false, lastErr}
	}

	pay, err := c.do(ctx, "POST", "/api/OnlineWPayment", map[string]string{
		"MobileNo": c.InternalID, "OrderNumber": orderNo, "OrderAmount": totalStr,
		"ouid": "2", "Otp": c.PIN, "p1": c.RegNo,
	})
	if err != nil {
		return orderNo, &PurchaseError{true, fmt.Errorf("payment call failed: %w", err)}
	}
	if s, ok := pay.(string); ok && strings.HasPrefix(s, "1|") {
		return orderNo, nil
	}
	return orderNo, &PurchaseError{true, fmt.Errorf("payment not confirmed: %v", pay)}
}

func orDefault(s, d string) string {
	if s == "" {
		return d
	}
	return s
}
