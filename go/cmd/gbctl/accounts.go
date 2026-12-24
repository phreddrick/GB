package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"

	"github.com/phreddrick/GB/go/internal/admin"
	"github.com/phreddrick/GB/go/internal/browseraccount"
	"github.com/phreddrick/GB/go/internal/operatorenroll"
	"github.com/phreddrick/GB/go/internal/wirejson"
)

func accountsCommand(ctx context.Context, c *admin.Client, args []string, out, stderr io.Writer) int {
	var result *admin.Response
	var err error
	switch {
	case len(args) == 3 && (args[0] == "approver-event" || args[0] == "rebind-approver") && args[1] == "-f":
		raw, e := operatorenroll.ReadProtected(args[2])
		if e != nil || len(raw) > 8192 {
			return exitUsage
		}
		if args[0] == "approver-event" {
			var q browseraccount.EventQuery
			if wirejson.Decode(raw, &q) != nil {
				return exitUsage
			}
			result, err = c.ApproverEvent(ctx, q)
		} else {
			var in browseraccount.Rebind
			if wirejson.Decode(raw, &in) != nil {
				return exitUsage
			}
			result, err = c.RebindApprover(ctx, in)
		}

	case len(args) == 3 && (args[0] == "grant-approver" || args[0] == "revoke-approver" || args[0] == "approver-status") && args[1] == "-f":
		raw, e := operatorenroll.ReadProtected(args[2])
		var spec struct {
			Account  string                  `json:"account"`
			External browseraccount.External `json:"external"`
		}
		if e != nil || len(raw) > 4096 || wirejson.Decode(raw, &spec) != nil {
			_, _ = fmt.Fprintln(stderr, "gbctl: invalid or unprotected approver file")
			return exitUsage
		}
		change := browseraccount.ApproverChange{Account: spec.Account, External: spec.External, Enabled: args[0] == "grant-approver"}
		result, err = c.Approver(ctx, change, args[0] == "approver-status")
	case len(args) >= 1 && args[0] == "list" && len(args) <= 2:
		after := ""
		if len(args) == 2 {
			after = args[1]
		}
		result, err = c.AccountRequests(ctx, after)
	case len(args) == 3 && (args[0] == "preview" || args[0] == "decide") && args[1] == "-f":
		raw, e := operatorenroll.ReadProtected(args[2])
		var d browseraccount.Decision
		if e != nil || len(raw) > 4096 || wirejson.Decode(raw, &d) != nil || !d.Valid() {
			_, _ = fmt.Fprintln(stderr, "gbctl: invalid or unprotected account decision file")
			return exitUsage
		}
		result, err = c.AccountDecision(ctx, args[0], d)
	default:
		_, _ = fmt.Fprintln(stderr, "gbctl accounts list [after-id] | preview -f claim.json | decide -f reviewed.json | grant-approver/revoke-approver/approver-status -f principal.json | approver-event/rebind-approver -f context.json")
		return exitUsage
	}
	if err != nil {
		if errors.Is(err, admin.ErrUnauthorized) {
			_, _ = fmt.Fprintln(stderr, "gbctl: private admin token rejected")
			return exitAuth
		}
		var httpErr *admin.Error
		if errors.As(err, &httpErr) && (httpErr.Code == 409 || httpErr.Code == 400) {
			_, _ = fmt.Fprintln(stderr, "gbctl: request context or decision refused")
			return exitRefused
		}
		_, _ = fmt.Fprintln(stderr, "gbctl: no confirmed result; inspect the request or approver status before retrying")
		return exitServer
	}
	if e := json.NewEncoder(out).Encode(result.Result); e != nil {
		return exitServer
	}
	return exitOK
}
