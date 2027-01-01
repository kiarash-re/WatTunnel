package mgr

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"strings"
	"time"
)

// reportMeasure runs after the probe has come alive. OK records that handshake
// even when neither transfer completes. The engine allows one test at a time
// per tunnel, so give each direction a fresh deadline and run them in order.
func reportMeasure(ctx context.Context, mp, mb int) result {
	r := result{OK: true}
	client := &http.Client{
		Transport:     &http.Transport{},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	defer client.CloseIdleConnections()
	addr := fmt.Sprintf("127.0.0.1:%d", mp)
	var reasons []string
	var statsErr error
	var quickKiB int
	var lastRTT float64
	var samples int
	sample := func() {
		var st struct {
			QuickKiB int     `json:"quick_test_kib"`
			RTT      float64 `json:"rtt_ms"`
			SRTT     float64 `json:"srtt_ms"`
			Loss     float64 `json:"loss_pct"`
		}
		if err := reportGet(ctx, client, "http://"+addr+"/stats", 2*time.Second, &st); err != nil {
			statsErr = err
			return
		}
		quickKiB = st.QuickKiB
		r.Loss = max(r.Loss, st.Loss)
		if st.RTT <= 0 {
			st.RTT = st.SRTT
		}
		if st.RTT > 0 {
			if samples > 0 {
				r.Jitter += math.Abs(st.RTT - lastRTT)
			}
			lastRTT = st.RTT
			r.RTT += lastRTT
			samples++
		}
	}

	sample()
	if mb == 0 && quickKiB != 64 {
		r.State = "connected"
		r.Why = "Connected. This engine did not advertise a 64 KiB quick check"
		if statsErr != nil {
			r.Why = "stats: " + statsErr.Error()
		}
		return r
	}
	for _, dir := range []string{"down", "up"} {
		if ctx.Err() != nil {
			break
		}
		url := speedtestURL(addr, dir, mb)
		if mb == 0 {
			url = fmt.Sprintf("http://%s/speedtest?dir=%s&kib=64&streams=1", addr, dir)
		}
		var sr struct {
			speedtestResult
			Bytes uint64 `json:"bytes"`
		}
		err := reportGet(ctx, client, url, reportTimeout(mb, lastRTT), &sr)
		switch {
		case err != nil:
			reasons = append(reasons, dir+": "+err.Error())
		case !sr.OK:
			reasons = append(reasons, dir+": "+orStr(sr.Error, "speed test failed"))
		case mb == 0 && sr.Bytes != 64<<10:
			reasons = append(reasons, fmt.Sprintf("%s: expected 64 KiB, engine reported %d bytes", dir, sr.Bytes))
		case sr.MBPerS <= 0:
			reasons = append(reasons, dir+": no measured rate")
		case dir == "down":
			r.Down = sr.MBPerS
		default:
			r.Up = sr.MBPerS
		}
		if ctx.Err() == nil {
			sample()
		}
	}
	// Mean RTT, mean absolute change between consecutive valid samples,
	// and peak reported loss over the two transfers.
	if samples > 0 {
		r.RTT /= float64(samples)
	}
	if samples > 1 {
		r.Jitter /= float64(samples - 1)
	}
	if statsErr != nil {
		reasons = append(reasons, "stats: "+statsErr.Error())
	}
	switch {
	case r.Down == 0 && r.Up == 0:
		r.State = "connected"
	case r.Down == 0 || r.Up == 0:
		r.State = "partial"
	case r.Loss >= 5 || r.Jitter >= 50:
		r.State = "unstable"
		reasons = append(reasons, fmt.Sprintf("loss %.1f%%, jitter %.1f ms", r.Loss, r.Jitter))
	case mb > 0 && min(r.Down, r.Up) < 0.125:
		// A 64 KiB transfer is dominated by setup time, so don't rate its capacity.
		r.State = "slow"
		reasons = append(reasons, "throughput below 1 Mbit/s")
	default:
		r.State = "working"
	}
	r.Why = strings.Join(reasons, ", ")
	return r
}

// Allow setup and four round trips in addition to the payload budget, capped
// at the engine's three-minute stream limit.
func reportTimeout(mb int, rttMS float64) time.Duration {
	base := 5
	if mb > 0 {
		base = 16 + 2*min(mb, 82)
	}
	return min(3*time.Minute, time.Duration(base)*time.Second+time.Duration(4*min(rttMS, 5000))*time.Millisecond)
}

func reportGet(ctx context.Context, client *http.Client, url string, timeout time.Duration, dst any) error {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 256))
		return fmt.Errorf("HTTP %s", strings.Join(strings.Fields(resp.Status+" "+string(b)), " "))
	}
	return json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(dst)
}
