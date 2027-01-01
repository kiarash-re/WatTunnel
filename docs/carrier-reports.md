# Carrier reports for existing tunnels

Open **Test carriers** on the entry. Select a mode and ranking policy, then start the test. The panel saves results without changing the active carrier. **Switch**, **Build bond** and **Add as Leg** are separate actions and may restart both ends. Matrix reports are for diagnosis only. A fixed tunnel can switch to supported single direct carriers or add supported reverse legs through its paired exit.

| Mode | Work performed |
| --- | --- |
| Quick | Check link readiness, then request 64 KiB in each direction if the local engine advertises support. Rates are estimates. |
| Full | Start with Quick. Measure connected paths separately with 2 MiB each way. Confirm up to three leading paths with 4–32 MiB each way. |
| Matrix | Check compatible source and peer addresses per direct carrier. Check configured entry addresses for paired reverse listeners. Run larger transfers on one leading path per variant, then confirm up to three. |

Up to four independent direct clients can check connectivity together. Bulk transfers and reverse listeners run serially. Raw carriers, CDN and shaped variants do not share that parallel batch. Traffic consumes bandwidth. The operation has a 30-minute limit. A large matrix on a filtered network may require narrower carrier selections.

## How to read results

- **Working** means both transfers completed. **Connected** can mean that only a link was confirmed. Read the row note for older engines and small Matrix estimates.
- **Partial** means only one direction completed. **Slow** flags bulk throughput below 1 Mbit/s in either direction.
- **Unstable** flags at least 5% observed loss, at least 50 ms mean absolute change between RTT samples, or a failed or degraded confirmation. A successful earlier measurement survives a failed confirmation.
- **Unreachable** means the probe saw metrics but no link before the deadline. **Error** indicates a local or remote setup or measurement problem. **Skipped** indicates an interrupted row.

The report gives complete measurements priority. Balanced scores combined speed with penalties for latency, loss and jitter. Gaming favors low latency and jitter. Stability emphasizes loss and jitter. Download and Upload use the corresponding rate. Bond prioritizes compatible transports and penalizes loss and jitter. This ranks candidates and does not benchmark every possible bond.

## Route selection and isolation

Direct tests use the configured source and peer addresses with the carrier listener port from the test plan. Quick and Full can try two alternative direct routes when the initial connection fails. Matrix lists compatible pairs explicitly. CDN uses its own edge selection. The exit chooses its outbound source for reverse tests. ICMP has no per-port listener.

A paired reverse report prepares a disposable exit and uses its credentials and listeners for the reverse probes. A fixed tunnel uses a disposable exit for the whole report. Unpaired auto tunnels rely on their existing plan. The manager cleans up temporary listeners and rules on exit. An interrupted cleanup can be retried on the next test or by auto-heal. Provider firewalls must separately allow the return path.

## Manager CLI

```sh
wattun-manager auto-test NAME --report-mode quick --test direct
wattun-manager auto-test NAME --report-mode full --rank-policy gaming
wattun-manager auto-test NAME --report-mode matrix --rank-policy stability --carriers tls/d,tls/r
```

Use the report flags on **auto-test** only. The existing unattended selection workflow without these flags and the pairing and creation wizards retain their previous behavior. The panel defaults to Full and Balanced. The manager accepts WAT_TEST_DIRECT_SECONDS and WAT_TEST_REVERSE_SECONDS from 1 to 120 seconds per attempt. Defaults are 12 and 36 seconds. A link timeout can trigger two retries.
