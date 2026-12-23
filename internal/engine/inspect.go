package engine

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"haul/internal/core"
)

func Inspect(ctx context.Context, raw string, n core.Network) (string, error) {
	if _, err := core.Filename(raw); err != nil {
		return "", err
	}
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	start := time.Now()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, raw, nil)
	req.Header.Set("Range", "bytes=0-0")
	req.Header.Set("Accept-Encoding", "identity")
	client, err := networkClient(n)
	if err != nil {
		return "", err
	}
	defer client.CloseIdleConnections()
	resp, err := client.Do(req)
	if err != nil {
		return "", errors.New("probe failed, check network and URL")
	}
	defer resp.Body.Close()
	redirects := 0
	for prev := resp.Request.Response; prev != nil; prev = prev.Request.Response {
		redirects++
	}
	size := resp.ContentLength
	ranges, confidence := "unsupported", "restart only"
	switch resp.StatusCode {
	case 206:
		total, ok := strings.CutPrefix(resp.Header.Get("Content-Range"), "bytes 0-0/")
		size, err = strconv.ParseInt(total, 10, 64)
		var b [1]byte
		if _, readErr := io.ReadFull(resp.Body, b[:]); !ok || err != nil || size <= 0 || readErr != nil {
			return "", errors.New("invalid range response")
		}
		ranges, confidence = "verified", "compare saved bytes"
		if tag := resp.Header.Get("ETag"); len(tag) >= 2 && strings.HasPrefix(tag, "\"") && strings.HasSuffix(tag, "\"") {
			confidence = "strong ETag"
		}
	case 200:
	default:
		return "", fmt.Errorf("probe returned HTTP %d", resp.StatusCode)
	}
	return fmt.Sprintf("%s · %s · %d redirects · %d ms · ranges %s · %s · %d connections", resp.Request.URL.Host, core.Bytes(size), redirects, time.Since(start).Milliseconds(), ranges, confidence, core.SuggestedConnections(size, ranges)), nil
}
