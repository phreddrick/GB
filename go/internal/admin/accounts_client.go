package admin

import (
	"context"
	"encoding/json"
	"net/http"

	"github.com/phreddrick/GB/go/internal/browseraccount"
	"github.com/phreddrick/GB/go/internal/enrollmentapi"
	"github.com/phreddrick/GB/go/internal/wirejson"
)

const requestsPath = "/admin/v1/account-requests"

// Never follow a redirect with an operator credential or a decision.
func (c *Client) accountClient() *Client {
	copy := *c
	hc := http.Client{}
	if c.HTTP != nil {
		hc = *c.HTTP
	}
	hc.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	copy.HTTP = &hc
	return &copy
}
func (c *Client) AccountRequests(ctx context.Context, after string) (*Response, error) {
	path := requestsPath
	if after != "" {
		if !enrollmentapi.ID(after, 64) {
			return nil, ErrBadResponse
		}
		path += "?after=" + after
	}
	return c.accountClient().doOp(ctx, http.MethodGet, path, "account-requests.list", nil, func(raw json.RawMessage) (any, error) {
		var rows []browseraccount.Request
		if wirejson.Decode(raw, &rows) != nil || len(rows) > 50 {
			return nil, ErrBadResponse
		}
		previous := after
		for _, r := range rows {
			if !r.Valid() || r.ID <= previous {
				return nil, ErrBadResponse
			}
			previous = r.ID
		}
		return rows, nil
	})
}
func (c *Client) AccountDecision(ctx context.Context, op string, d browseraccount.Decision) (*Response, error) {
	if (op != "preview" && op != "decide") || !d.Valid() {
		return nil, ErrBadResponse
	}
	return c.accountClient().doOp(ctx, http.MethodPost, requestsPath+"/"+op, "account-requests."+op, d, func(raw json.RawMessage) (any, error) {
		if op == "preview" {
			var preview browseraccount.Decision
			if wirejson.Decode(raw, &preview) != nil || !preview.Matches(d) || !preview.Reviewed() {
				return nil, ErrBadResponse
			}
			return preview, nil
		}
		var row browseraccount.Request
		if wirejson.Decode(raw, &row) != nil || !row.Confirms(d) {
			return nil, ErrBadResponse
		}
		return row, nil
	})
}
