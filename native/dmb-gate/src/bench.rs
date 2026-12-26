use dmb_core::process::{new_command, status_with_peak_memory};
use serde::Serialize;
use std::io::{BufRead, BufReader, Write};
use std::net::TcpStream;
use std::process::{ExitCode, Stdio};
use std::sync::{Arc, Mutex};
use std::thread;
use std::time::{Duration, Instant};

#[derive(Clone, Debug, Serialize)]
pub struct HttpBenchResult {
    pub mode: &'static str,
    pub url: String,
    pub concurrency: usize,
    pub duration_s: f64,
    pub requests: usize,
    pub errors: usize,
    pub rps: f64,
    pub p50_ms: f64,
    pub p95_ms: f64,
    pub p99_ms: f64,
    pub max_ms: f64,
}

#[derive(Clone, Debug, Serialize)]
pub struct CmdBenchResult {
    pub mode: &'static str,
    pub runs: usize,
    pub errors: usize,
    pub min_ms: f64,
    pub p50_ms: f64,
    pub p95_ms: f64,
    pub max_ms: f64,
    pub peak_mb: f64,
    #[serde(skip)]
    pub peak_bytes: u64,
}

pub fn percentile(sorted_vals: &[f64], pct: f64) -> f64 {
    if sorted_vals.is_empty() {
        return 0.0;
    }
    let raw = ((pct / 100.0) * sorted_vals.len() as f64).ceil() as isize - 1;
    let idx = raw.clamp(0, (sorted_vals.len() - 1) as isize) as usize;
    sorted_vals[idx]
}

fn round3(v: f64) -> f64 {
    (v * 1000.0).round() / 1000.0
}

fn round1(v: f64) -> f64 {
    (v * 10.0).round() / 10.0
}

fn parse_http_url(url: &str) -> Result<(String, u16, String), String> {
    let rest = url
        .strip_prefix("http://")
        .ok_or_else(|| format!("only http:// local benchmark URLs are supported (got {url:?})"))?;
    let (host_port, path) = match rest.find('/') {
        Some(idx) => (&rest[..idx], &rest[idx..]),
        None => (rest, "/"),
    };
    let (host, port) = if host_port.starts_with('[') {
        let close = host_port
            .find(']')
            .ok_or_else(|| format!("unclosed IPv6 bracket in {url:?}"))?;
        let h = &host_port[..=close];
        let after = &host_port[close + 1..];
        if after.is_empty() {
            (h.to_string(), 80u16)
        } else if let Some(p) = after.strip_prefix(':') {
            let port_n = p.parse::<u16>().map_err(|_| format!("invalid port in {url:?}"))?;
            (h.to_string(), port_n)
        } else {
            return Err(format!("invalid host/port in {url:?}"));
        }
    } else if let Some((h, p)) = host_port.rsplit_once(':') {
        let port_n = p.parse::<u16>().map_err(|_| format!("invalid port in {url:?}"))?;
        (h.to_string(), port_n)
    } else {
        (host_port.to_string(), 80u16)
    };
    Ok((host, port, path.to_string()))
}

fn read_http_response(reader: &mut impl BufRead) -> Result<(u16, bool), String> {
    let mut status_line = String::new();
    let n = reader.read_line(&mut status_line).map_err(|e| e.to_string())?;
    if n == 0 {
        return Err("EOF reading status".to_string());
    }
    let status = status_line
        .split_whitespace()
        .nth(1)
        .and_then(|s| s.parse::<u16>().ok())
        .ok_or_else(|| format!("malformed status line: {status_line}"))?;

    let mut content_length: Option<usize> = None;
    let mut chunked = false;
    let mut close = false;
    loop {
        let mut line = String::new();
        let h = reader.read_line(&mut line).map_err(|e| e.to_string())?;
        if h == 0 || line == "\r\n" || line == "\n" {
            break;
        }
        if let Some((k, v)) = line.split_once(':') {
            let kl = k.trim().to_ascii_lowercase();
            let vl = v.trim().to_ascii_lowercase();
            if kl == "content-length" {
                content_length = vl.parse::<usize>().ok();
            } else if kl == "transfer-encoding" && vl.contains("chunked") {
                chunked = true;
            } else if kl == "connection" && vl.contains("close") {
                close = true;
            }
        }
    }

    if chunked {
        loop {
            let mut sz_line = String::new();
            reader.read_line(&mut sz_line).map_err(|e| e.to_string())?;
            let hex_part = sz_line.split(';').next().unwrap_or("").trim();
            let sz = usize::from_str_radix(hex_part, 16).map_err(|e| e.to_string())?;
            if sz == 0 {
                loop {
                    let mut trail = String::new();
                    let n = reader.read_line(&mut trail).map_err(|e| e.to_string())?;
                    if n == 0 || trail == "\r\n" || trail == "\n" {
                        break;
                    }
                }
                break;
            }
            let mut buf = vec![0u8; sz + 2];
            reader.read_exact(&mut buf).map_err(|e| e.to_string())?;
        }
    } else if let Some(len) = content_length {
        let mut remaining = len;
        let mut buf = [0u8; 4096];
        while remaining > 0 {
            let chunk = remaining.min(buf.len());
            reader
                .read_exact(&mut buf[..chunk])
                .map_err(|e| e.to_string())?;
            remaining -= chunk;
        }
    } else if close {
        let mut sink = Vec::new();
        let _ = reader.read_to_end(&mut sink);
    }

    Ok((status, !close))
}

pub fn run_http_bench(
    url: &str,
    concurrency: usize,
    duration_s: f64,
    gzip: bool,
    warmup_s: f64,
) -> Result<HttpBenchResult, String> {
    let (host, port, path) = parse_http_url(url)?;
    let addr = format!("{host}:{port}");
    let req_bytes = if gzip {
        format!(
            "GET {path} HTTP/1.1\r\nHost: {host}:{port}\r\nConnection: keep-alive\r\nAccept-Encoding: gzip\r\n\r\n"
        )
    } else {
        format!("GET {path} HTTP/1.1\r\nHost: {host}:{port}\r\nConnection: keep-alive\r\n\r\n")
    }
    .into_bytes();

    let start = Instant::now();
    let record_after = start + Duration::from_secs_f64(warmup_s.max(0.0));
    let stop_at = record_after + Duration::from_secs_f64(duration_s.max(0.01));

    let shared = Arc::new(Mutex::new((Vec::<f64>::new(), 0usize, 0usize)));
    let mut handles = Vec::new();
    let workers = concurrency.max(1);
    for _ in 0..workers {
        let addr_c = addr.clone();
        let req_c = req_bytes.clone();
        let sh = Arc::clone(&shared);
        handles.push(thread::spawn(move || {
            let mut local_lats = Vec::new();
            let mut local_err = 0usize;
            let mut local_tot = 0usize;
            let mut conn: Option<BufReader<TcpStream>> = None;

            while Instant::now() < stop_at {
                let now = Instant::now();
                if conn.is_none() {
                    match TcpStream::connect(&addr_c) {
                        Ok(s) => {
                            let _ = s.set_read_timeout(Some(Duration::from_secs(5)));
                            let _ = s.set_write_timeout(Some(Duration::from_secs(5)));
                            let _ = s.set_nodelay(true);
                            conn = Some(BufReader::new(s));
                        }
                        Err(_) => {
                            if now >= record_after {
                                local_tot += 1;
                                local_err += 1;
                            }
                            thread::sleep(Duration::from_millis(5));
                            continue;
                        }
                    }
                }
                let s = conn.as_mut().expect("checked invariant");
                let t0 = Instant::now();
                let res = s
                    .get_mut()
                    .write_all(&req_c)
                    .map_err(|e| e.to_string())
                    .and_then(|_| read_http_response(s));
                let dt_ms = t0.elapsed().as_secs_f64() * 1000.0;
                match res {
                    Ok((status, keep_alive)) => {
                        if !keep_alive {
                            conn = None;
                        }
                        if now >= record_after {
                            local_tot += 1;
                            if status >= 400 {
                                local_err += 1;
                            } else {
                                local_lats.push(dt_ms);
                            }
                        }
                    }
                    Err(_) => {
                        conn = None;
                        if now >= record_after {
                            local_tot += 1;
                            local_err += 1;
                        }
                    }
                }
            }
            let mut guard = sh.lock().unwrap_or_else(|e| e.into_inner());
            guard.0.extend(local_lats);
            guard.1 += local_err;
            guard.2 += local_tot;
        }));
    }
    for h in handles {
        let _ = h.join();
    }
    let mut guard = shared.lock().unwrap_or_else(|e| e.into_inner());
    guard.0.sort_by(|a, b| a.total_cmp(b));
    let lats = &guard.0;
    let errors = guard.1;
    let total = guard.2;
    let rps = round1(total as f64 / duration_s.max(1e-6));
    Ok(HttpBenchResult {
        mode: "http",
        url: url.to_string(),
        concurrency: workers,
        duration_s,
        requests: total,
        errors,
        rps,
        p50_ms: round3(percentile(lats, 50.0)),
        p95_ms: round3(percentile(lats, 95.0)),
        p99_ms: round3(percentile(lats, 99.0)),
        max_ms: lats.last().copied().map(round3).unwrap_or(0.0),
    })
}

pub fn run_cmd_bench(cmd: &[String], runs: usize, warmup: usize) -> Result<CmdBenchResult, String> {
    let Some((prog, rest)) = cmd.split_first() else {
        return Err("cmd requires a command after --".to_string());
    };
    for _ in 0..warmup {
        let _ = new_command(prog)
            .args(rest)
            .stdout(Stdio::null())
            .stderr(Stdio::null())
            .status();
    }
    let mut times_ms = Vec::with_capacity(runs);
    let mut errors = 0usize;
    let mut peak = 0u64;
    for _ in 0..runs {
        let t0 = Instant::now();
        let result = status_with_peak_memory(
            new_command(prog).args(rest).stdout(Stdio::null()).stderr(Stdio::null()),
        );
        let dt_ms = t0.elapsed().as_secs_f64() * 1000.0;
        times_ms.push(dt_ms);
        match result {
            Ok((status, bytes)) => {
                peak = peak.max(bytes);
                errors += usize::from(!status.success());
            }
            Err(_) => errors += 1,
        }
    }
    times_ms.sort_by(|a, b| a.total_cmp(b));
    Ok(CmdBenchResult {
        mode: "cmd",
        runs,
        errors,
        min_ms: times_ms.first().copied().map(round3).unwrap_or(0.0),
        p50_ms: round3(percentile(&times_ms, 50.0)),
        p95_ms: round3(percentile(&times_ms, 95.0)),
        max_ms: times_ms.last().copied().map(round3).unwrap_or(0.0),
        peak_mb: round1(peak as f64 / BYTES_PER_MB),
        peak_bytes: peak,
    })
}

fn validate_options(args: &[String]) -> Option<ExitCode> {
    const USAGE: &str = "dmb gate bench http --url URL [--concurrency N] [--duration SECONDS] [--warmup SECONDS] [--gzip] [--json] | cmd [--runs N] [--warmup N] [--max-peak-mb MB] [--json] [--] COMMAND [ARG...]";
    if let Some(sub) = args.first().map(String::as_str) {
        match sub {
            "http" => {
                if let Some(code) = dmb_gate_base::util::gate_args("bench http", &args[1..], USAGE, &["--gzip", "--json"], &["--url", "--concurrency", "--duration", "--warmup"], 0, false, false) { return Some(code); }
            }
            "cmd" => {
                let mut end = 1;
                while end < args.len() {
                    match args[end].as_str() {
                        "--" => break,
                        "--runs" | "--warmup" | "--max-peak-mb" => {
                            end += 1;
                            if end < args.len() && !args[end].starts_with('-') { end += 1; }
                        }
                        option if option.starts_with('-') => end += 1,
                        _ => break,
                    }
                }
                if let Some(code) = dmb_gate_base::util::gate_args("bench cmd", &args[1..end], USAGE, &["--json"], &["--runs", "--warmup", "--max-peak-mb"], 0, false, false) { return Some(code); }
            }
            "--help" | "-h" | "help" if args.len() == 1 => { println!("Usage: {USAGE}"); return Some(ExitCode::SUCCESS); }
            _ => {}
        }
    }
    None
}

const BYTES_PER_MB: f64 = 1024.0 * 1024.0;

/// Compares unrounded values, so a peak just over the limit fails even when it prints as equal.
fn over_budget(peak_bytes: u64, limit_mb: f64) -> bool {
    peak_bytes as f64 > limit_mb * BYTES_PER_MB
}

struct CmdOptions {
    runs: usize,
    warmup: usize,
    max_peak_mb: Option<f64>,
    as_json: bool,
    command: Vec<String>,
}

/// Reads options that [`validate_options`] already checked for unknown flags and missing values.
fn parse_cmd_options(args: &[String]) -> Result<CmdOptions, String> {
    let mut options = CmdOptions { runs: 10, warmup: 2, max_peak_mb: None, as_json: false, command: Vec::new() };
    let mut rest = args.iter();
    while let Some(arg) = rest.next() {
        match arg.as_str() {
            "--json" => options.as_json = true,
            "--runs" => options.runs = rest.next().and_then(|v| v.parse().ok()).unwrap_or(options.runs),
            "--warmup" => options.warmup = rest.next().and_then(|v| v.parse().ok()).unwrap_or(options.warmup),
            "--max-peak-mb" => {
                let value = rest.next().map_or("", String::as_str);
                let limit = value.parse().ok().filter(|mb: &f64| mb.is_finite() && *mb > 0.0);
                options.max_peak_mb = Some(limit.ok_or_else(|| format!("--max-peak-mb needs a positive number, got '{value}'"))?);
            }
            first => {
                options.command.extend((first != "--").then(|| first.to_string()));
                options.command.extend(rest.by_ref().cloned());
            }
        }
    }
    if options.command.is_empty() {
        return Err("a command is required after --".to_string());
    }
    Ok(options)
}

fn run_cmd_cli(args: &[String]) -> ExitCode {
    let measured = parse_cmd_options(args)
        .and_then(|options| Ok((run_cmd_bench(&options.command, options.runs, options.warmup)?, options)));
    let (res, options) = match measured {
        Ok(measured) => measured,
        Err(e) => {
            eprintln!("bench cmd: {e}");
            return ExitCode::from(2);
        }
    };
    if options.as_json {
        println!("{}", serde_json::to_string_pretty(&res).expect("valid json"));
    } else {
        println!(
            "CMD runs={} min={}ms p50={}ms p95={}ms max={}ms peak={}MB errors={}",
            res.runs, res.min_ms, res.p50_ms, res.p95_ms, res.max_ms, res.peak_mb, res.errors
        );
    }
    let exceeded = options.max_peak_mb.filter(|&limit| over_budget(res.peak_bytes, limit));
    if let Some(limit) = exceeded {
        eprintln!("bench cmd: peak memory {:.3}MB is over the {limit}MB budget", res.peak_bytes as f64 / BYTES_PER_MB);
    }
    if res.errors > 0 || exceeded.is_some() {
        ExitCode::from(1)
    } else {
        ExitCode::SUCCESS
    }
}

pub fn run(args: &[String]) -> ExitCode {
    if let Some(code) = validate_options(args) { return code; }
    let Some(subcmd) = args.first().map(String::as_str) else {
        eprintln!("Usage: dmb-gate bench <http|cmd> ...");
        return ExitCode::from(2);
    };
    let mut as_json = false;
    match subcmd {
        "http" => {
            let mut url = String::new();
            let mut concurrency = 16usize;
            let mut duration = 3.0f64;
            let mut warmup = 0.5f64;
            let mut gzip = false;
            let mut i = 1;
            while i < args.len() {
                match args[i].as_str() {
                    "--url" if i + 1 < args.len() => {
                        url = args[i + 1].clone();
                        i += 2;
                    }
                    "--concurrency" if i + 1 < args.len() => {
                        concurrency = args[i + 1].parse().unwrap_or(16);
                        i += 2;
                    }
                    "--duration" if i + 1 < args.len() => {
                        duration = args[i + 1].parse().unwrap_or(3.0);
                        i += 2;
                    }
                    "--warmup" if i + 1 < args.len() => {
                        warmup = args[i + 1].parse().unwrap_or(0.5);
                        i += 2;
                    }
                    "--gzip" => {
                        gzip = true;
                        i += 1;
                    }
                    "--json" => {
                        as_json = true;
                        i += 1;
                    }
                    _ => i += 1,
                }
            }
            if url.is_empty() {
                eprintln!("bench http requires --url");
                return ExitCode::from(2);
            }
            let res = match run_http_bench(&url, concurrency, duration, gzip, warmup) {
                Ok(r) => r,
                Err(e) => {
                    eprintln!("bench http error: {e}");
                    return ExitCode::from(2);
                }
            };
            if as_json {
                println!("{}", serde_json::to_string_pretty(&res).expect("valid json"));
            } else {
                println!(
                    "HTTP {} c={} rps={} p50={}ms p95={}ms p99={}ms max={}ms errors={}/{}",
                    res.url,
                    res.concurrency,
                    res.rps,
                    res.p50_ms,
                    res.p95_ms,
                    res.p99_ms,
                    res.max_ms,
                    res.errors,
                    res.requests
                );
            }
            if res.errors > 0 {
                ExitCode::from(1)
            } else {
                ExitCode::SUCCESS
            }
        }
        "cmd" => run_cmd_cli(&args[1..]),
        other => {
            eprintln!("dmb-gate bench: unknown subcommand '{other}' (expected http or cmd)");
            ExitCode::from(2)
        }
    }
}

#[cfg(test)]
mod tests {
    use std::io::Read;

    #[test]
    fn autonomy_flags_bench_rejects_options_before_starting_commands() {
        let args = |v: &[&str]| v.iter().map(|s| s.to_string()).collect::<Vec<_>>();
        assert_eq!(super::run(&args(&["--help"])), std::process::ExitCode::SUCCESS);
        assert_eq!(super::run(&args(&["http", "--url", "--json"])), std::process::ExitCode::from(2));
        assert_eq!(super::run(&args(&["cmd", "--bogus", "should-not-run"])), std::process::ExitCode::from(2));
        assert_eq!(super::run(&args(&["cmd", "--runs", "--json"])), std::process::ExitCode::from(2));
        for bad in ["0", "-5", "lots", "NaN", "inf"] {
            assert_eq!(super::run(&args(&["cmd", "--max-peak-mb", bad, "should-not-run"])), std::process::ExitCode::from(2), "{bad}");
        }
    }

    #[test]
    fn bench_cmd_enforces_the_memory_budget() {
        let git = |budget: &str| {
            let args = ["cmd", "--runs", "1", "--warmup", "0", "--max-peak-mb", budget, "--", "git", "--version"];
            super::run(&args.map(str::to_string))
        };
        assert_eq!(git("500"), std::process::ExitCode::SUCCESS);
        assert_eq!(git("0.1"), std::process::ExitCode::from(1));

        let hundred = 100 << 20;
        assert!(!super::over_budget(hundred, 100.0));
        assert!(super::over_budget(hundred + 1, 100.0));
    }

    use super::*;
    use std::net::TcpListener;
    use std::sync::atomic::{AtomicBool, Ordering};

    #[test]
    fn benchmarks_local_http_keepalive_and_percentiles() {
        assert_eq!(percentile(&[1.0, 2.0, 3.0, 4.0, 5.0], 50.0), 3.0);
        assert_eq!(percentile(&[1.0, 2.0, 3.0, 4.0, 5.0], 95.0), 5.0);

        let listener = TcpListener::bind("127.0.0.1:0").unwrap();
        let port = listener.local_addr().unwrap().port();
        listener.set_nonblocking(true).unwrap();
        let stop = Arc::new(AtomicBool::new(false));
        let stop_c = Arc::clone(&stop);
        let srv = thread::spawn(move || {
            while !stop_c.load(Ordering::SeqCst) {
                if let Ok((mut s, _)) = listener.accept() {
                    let _ = s.set_nonblocking(false);
                    let _ = s.set_read_timeout(Some(Duration::from_millis(200)));
                    let mut buf = [0u8; 512];
                    while let Ok(n) = s.read(&mut buf) {
                        if n == 0 {
                            break;
                        }
                        if s.write_all(b"HTTP/1.1 200 OK\r\nContent-Length: 2\r\nConnection: keep-alive\r\n\r\nok").is_err() {
                            break;
                        }
                    }
                } else {
                    thread::sleep(Duration::from_millis(5));
                }
            }
        });

        let url = format!("http://127.0.0.1:{port}/health");
        let res = run_http_bench(&url, 2, 0.15, false, 0.02).unwrap();
        stop.store(true, Ordering::SeqCst);
        let _ = srv.join();
        assert_eq!(res.errors, 0);
        assert!(res.requests > 0, "expected requests > 0");
    }

    #[test]
    fn parses_portless_ipv6_urls_and_drains_chunked_trailers() {
        assert_eq!(
            parse_http_url("http://[::1]/health").unwrap(),
            ("[::1]".to_string(), 80, "/health".to_string())
        );
        assert_eq!(
            parse_http_url("http://[::1]:8080/metrics").unwrap(),
            ("[::1]".to_string(), 8080, "/metrics".to_string())
        );
        assert!(parse_http_url("http://[::1/health").is_err());

        let listener = TcpListener::bind("127.0.0.1:0").unwrap();
        let addr = listener.local_addr().unwrap();
        let srv = thread::spawn(move || {
            let (mut s, _) = listener.accept().unwrap();
            let resp = b"HTTP/1.1 200 OK\r\nTransfer-Encoding: chunked\r\nConnection: keep-alive\r\n\r\n2\r\nok\r\n0\r\nX-Trailer-One: 1\r\nX-Trailer-Two: 2\r\n\r\n";
            s.write_all(resp).unwrap();
            s.write_all(resp).unwrap();
        });
        let mut client = BufReader::new(TcpStream::connect(addr).unwrap());
        assert_eq!(read_http_response(&mut client).unwrap(), (200, true));
        assert_eq!(read_http_response(&mut client).unwrap(), (200, true));
        let _ = srv.join();
    }
}
