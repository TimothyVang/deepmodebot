use crate::craft_scan::{arguments, call_bodies};
use regex::Regex;
use std::sync::LazyLock;

pub(crate) struct Output {
    pub offset: usize,
    pub missing_yuv420p: bool,
    pub unnormalized_audio: bool,
}

#[derive(Default)]
struct Options<'a> {
    video: Option<&'a str>,
    audio: Option<&'a str>,
    audio_rate: bool,
    pixel_format: Option<&'a str>,
    normalized: bool,
    no_video: bool,
    no_audio: bool,
}

impl<'a> Options<'a> {
    fn set(&mut self, flag: &str, value: &'a str) {
        match flag {
            "-c" | "-codec" => { self.video = Some(value); self.audio = Some(value); }
            "-vcodec" | "-c:v" | "-codec:v" | "-c:v:0" => self.video = Some(value),
            "-acodec" | "-c:a" | "-codec:a" | "-c:a:0" => self.audio = Some(value),
            "-b:a" => self.audio_rate = true,
            "-pix_fmt" | "-pix_fmt:v" => self.pixel_format = Some(value),
            "-af" | "-filter:a" | "-filter_complex" => {
                self.normalized = value.contains("loudnorm") || value.contains("ebur128");
            }
            _ => {}
        }
    }

    fn output(&self, offset: usize, name: &str) -> Output {
        let extension = name.rsplit_once('.').map(|(_, ext)| ext);
        let video = match self.video {
            Some(codec) => matches!(codec, "libx264" | "libx265" | "h264_nvenc" | "hevc_nvenc" | "libopenh264" | "h264" | "hevc"),
            None => matches!(extension, Some("mp4" | "mov")),
        };
        let audio = self.audio != Some("copy") && (self.audio.is_some() || self.audio_rate);
        Output {
            offset,
            missing_yuv420p: video && !self.no_video && self.pixel_format != Some("yuv420p"),
            unnormalized_audio: audio && !self.no_audio && !self.normalized,
        }
    }
}

fn unquote(s: &str) -> &str {
    s.trim().trim_matches(['\'', '"', '`'])
}

fn array(s: &str) -> Option<&str> {
    s.strip_prefix('[')?.strip_suffix(']')
}

fn executable(s: &str) -> bool {
    let name = unquote(s).rsplit(['/', '\\']).next().unwrap_or_default();
    name.eq_ignore_ascii_case("ffmpeg") || name.eq_ignore_ascii_case("ffmpeg.exe")
}

fn parse_outputs<'a>(offset: usize, tokens: impl Iterator<Item = &'a str>, out: &mut Vec<Output>) {
    let mut options = Options::default();
    let mut args = tokens.map(unquote).filter(|s| !s.is_empty());
    while let Some(token) = args.next() {
        match token {
            "-i" => {
                args.next();
                options = Options::default();
            }
            "-y" | "-n" | "-hide_banner" | "-nostdin" | "-shortest" | "-re" | "-stats" | "-nostats" | "-bitexact" => {}
            "-vn" => options.no_video = true,
            "-an" => options.no_audio = true,
            flag if flag.starts_with('-') && flag != "-" => {
                if let Some(value) = args.next() {
                    options.set(flag, value);
                }
            }
            name => {
                out.push(options.output(offset, name));
                options = Options::default();
            }
        }
    }
}

fn invocation(offset: usize, body: &str, wasm: bool, out: &mut Vec<Output>) {
    let mut args = arguments(body);
    let Some(first) = args.next() else { return };
    if let Some(items) = array(first) {
        let mut argv = arguments(items);
        if wasm || argv.next().is_some_and(executable) {
            parse_outputs(offset, argv, out);
        }
    } else if executable(first) {
        if let Some(items) = args.next().and_then(array) {
            parse_outputs(offset, arguments(items), out);
        }
    } else if wasm {
        parse_outputs(offset, arguments(body), out);
    } else {
        static WORD: LazyLock<Regex> = LazyLock::new(|| Regex::new(r#""[^"]*"|'[^']*'|[^\s]+"#).unwrap());
        let mut words = WORD.find_iter(unquote(first)).map(|m| m.as_str());
        if words.next().is_some_and(executable) {
            parse_outputs(offset, words, out);
        }
    }
}

pub(crate) fn mentions_ffmpeg(text: &str) -> bool {
    static FFMPEG: LazyLock<Regex> = LazyLock::new(|| Regex::new("(?i-u)ffmpeg").unwrap());
    FFMPEG.is_match(text)
}

pub(crate) fn encodes(text: &str) -> Vec<Output> {
    static CALL: LazyLock<Regex> = LazyLock::new(|| {
        Regex::new(r"\b(?:ffmpeg\.(?:exec|run)|spawn(?:Sync)?|exec(?:File)?(?:Sync)?|Popen|run|check_call|check_output|call|system)\s*\(").unwrap()
    });
    let mut out = Vec::new();
    if !mentions_ffmpeg(text) {
        return out;
    }
    for (offset, body) in call_bodies(text, &CALL) {
        invocation(offset, body, text[offset..].starts_with("ffmpeg."), &mut out);
    }
    out
}

#[cfg(test)]
mod tests {
    use crate::motion::scan_motion_file;

    #[test]
    fn frontend_motion_100_encode_options_belong_to_their_output() {
        let js = r#"spawn('ffmpeg', ['-i','in.mp4','frame.png']);
ffmpeg.exec(['-i','in.mov','-pix_fmt','yuv420p','one.mp4','two.mp4']);
exec('ffmpeg -i raw.wav -c:a aac -af loudnorm one.m4a');
execFile('ffmpeg',['-i','in.mov','-c:v','copy','-c:a','aac','two.mov']);
spawn('ffmpeg', ['-i', 'video.mp4', '-c', 'copy', 'backup.mp4']);"#;
        let (_, findings) = scan_motion_file("render.js", js);
        let ids: Vec<_> = findings.iter().map(|f| (f.rule, f.line)).collect();
        assert_eq!(ids, [("motion-encode-missing-yuv420p", 2), ("motion-audio-unnormalized", 4)]);
    }

    #[test]
    fn frontend_motion_100_ignore_documentation_and_commented_commands() {
        let py = "\"\"\"from manim import *\nrandom.random()\"\"\"\n# subprocess.run(['ffmpeg', '-c:v', 'libx264', 'fake.mp4'])\nsubprocess.run(['ffmpeg', '-i', 'clip#1.png', 'live.mp4']) # yuv420p";
        let (scene, findings) = scan_motion_file("render.py", py);
        assert!(!scene);
        assert_eq!(findings.len(), 1);
        assert_eq!((findings[0].rule, findings[0].line), ("motion-encode-missing-yuv420p", 4));
        let js = "/* spawn('ffmpeg', ['-c:a','aac','fake.m4a']) */\n// spawn('ffmpeg', ['-i','a.mov','fake.mp4'])";
        assert_eq!(scan_motion_file("render.js", js), (false, vec![]));
    }
}
