package tmdb

// Keys stay in: a Go error of a request carries its address, and an address may carry a key (api_key, apikey,
// access_token). Errors leave fetch with the keys cut out, clients are told what went wrong in general (clientErr),
// and nothing is logged with a key in it.

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strings"
)

var keyRe = regexp.MustCompile(`(?i)((?:api_?key|access_token)=)[^&\s"']*`)

// redact: a text with the keys in its addresses replaced by ***
func redact(s string) string { return keyRe.ReplaceAllString(s, "${1}***") }

// redactErr: err with the keys out of its text (TMDB's own answers — upstreamError — stay as they are)
func redactErr(err error) error {
	var ue upstreamError
	if err == nil || errors.As(err, &ue) || errors.Is(err, errNoMaster) {
		return err
	}
	return errors.New(redact(err.Error()))
}

// clientErr: what a client is told of a failed TMDB call (no addresses, no network details)
func clientErr(err error) string {
	var ue upstreamError
	switch {
	case errors.Is(err, errNoMaster):
		return err.Error()
	case errors.As(err, &ue):
		return ue.Error()
	}
	return "мастер-база не отвечает"
}

// errBadBody: the master answered 200 with something that is not what was asked (a challenge page, a cut-off body)
var errBadBody = errors.New("TMDB: not the answer asked for")

// checkBody: an API answer must be JSON, an image an image
func checkBody(upstream string, data []byte, cut bool) error {
	if cut {
		return fmt.Errorf("%w: too large", errBadBody)
	}
	if strings.HasPrefix(upstream, apiBase) {
		if !json.Valid(data) {
			return errBadBody
		}
		return nil
	}
	if strings.HasPrefix(upstream, imgBase) {
		ct := http.DetectContentType(data)
		if strings.HasPrefix(ct, "image/") {
			return nil
		}
		if strings.HasSuffix(strings.SplitN(upstream, "?", 2)[0], ".svg") && strings.Contains(string(data[:min(len(data), 1024)]), "<svg") {
			return nil
		}
		return errBadBody
	}
	return nil
}
