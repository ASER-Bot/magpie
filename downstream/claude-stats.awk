# Read only the numeric values and bounded labels emitted by claude_policy.
# Never echo input lines, paths, IDs, arbitrary fields or model output.
/claude_policy event=/ {
    split("", f)
    for (i = 1; i <= NF; ++i) {
        split($i, kv, "=")
        f[kv[1]] = kv[2]
    }
    if (f["event"] == "history") {
        if (f["blocked"] == "true") blocked++
        else allowed++
    }
    if (f["event"] == "initialize") {
        inits++
        ms += f["elapsed_ms"]
        if (f["ok"] == "false") initFailed++
        if (f["resume"] == "true" && f["ok"] == "false") resumeFailed++
    }
    if (f["event"] == "launch") {
        if (f["path"] == "full" || f["path"] == "transcript") cold++
        if (f["tui"] == "false") {
            reason = f["reason"]
            gsub(/"/, "", reason)
            if (reason !~ /^(third-party|unpasted|auto-mode|cache-marks|off|no-shim|image|os|missing)$/) reason = "other"
            reasons[reason]++
        }
    }
    if (f["event"] != "turn") next
    turns++
    if (f["tui"] == "true") tui++
    if (f["path"] == "live" || f["path"] == "tools") reused++
    if (f["path"] == "resume") resumed++
    if (f["images"]+0 > 0) {
        images++
        if (f["code"] == "200") image200++
    }
    if (f["code"]+0 < 0) redo++
    readTokens += f["cache_read"]
    written += f["cache_creation"]
    if (f["live"]+0 > live) live = f["live"]+0
    if (f["waiting"]+0 > waiting) waiting = f["waiting"]+0
}
END {
    printf "turns=%d tui=%d print=%d redo_signals=%d\n", turns, tui, turns-tui, redo
    printf "reused=%d resumed=%d cold_launches=%d blocked_history=%d allowed_history=%d\n", reused, resumed, cold, blocked, allowed
    printf "initialize=%d init_failed=%d resume_init_failed=%d", inits, initFailed, resumeFailed
    if (inits) printf " mean_ms=%.1f", ms/inits
    printf "\nturns_with_images=%d image_turns_200=%d peak_live_sample=%d peak_queue_sample=%d\n", images, image200, live, waiting
    printf "cache_read=%.0f cache_creation=%.0f\n", readTokens, written
    for (reason in reasons) printf "print_launch_reason=%s count=%d\n", reason, reasons[reason]
}
