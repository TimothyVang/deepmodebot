//! Reads recordings with FFmpeg, as a stream, so that a long one needs no more memory than a short one.

use std::io::{BufReader, Read};
use std::path::Path;
use std::process::{Child, Stdio};

use dmb_core::process::{new_command, run_cmd, which};

use crate::picture::{Picture, HEIGHT, WIDTH};
use crate::sound::{Sound, RATE};

const FASTEST: f64 = 60.0;

pub struct Recording {
    pub picture: Picture,
    /// `None` when the recording has no sound.
    pub sound: Option<Sound>,
}

fn tool(name: &str) -> Result<String, String> {
    which(name).map(|path| path.to_string_lossy().into_owned()).ok_or_else(|| format!("{name} is needed and is not on the PATH"))
}

/// Frames per second, and whether there is sound.
fn about(file: &str) -> Result<(f64, bool), String> {
    let result = run_cmd(&tool("ffprobe")?, &["-v", "error", "-show_entries", "stream=codec_type,avg_frame_rate", "-of", "csv=p=0", file]);
    if result.code != 0 { return Err(format!("cannot read {file}: {}", result.stderr.trim())); }
    let rate = result.stdout.lines().filter_map(|line| line.strip_prefix("video,")).find_map(|rate| {
        let (frames, seconds) = rate.trim().trim_end_matches(',').split_once('/')?;
        Some(frames.parse::<f64>().ok()? / seconds.parse::<f64>().ok()?).filter(|rate| rate.is_finite() && *rate > 0.0)
    }).ok_or_else(|| format!("{file} has no moving picture"))?;
    Ok((rate.min(FASTEST), result.stdout.lines().any(|line| line.starts_with("audio"))))
}

fn decode(args: &[&str]) -> Result<Child, String> {
    new_command(&tool("ffmpeg")?).args(["-v", "error", "-nostdin"]).args(args).arg("-")
        .stdin(Stdio::null()).stdout(Stdio::piped()).stderr(Stdio::null()).spawn().map_err(|error| format!("cannot start ffmpeg: {error}"))
}

/// Passes on `size` bytes at a time, and fails if FFmpeg does.
fn in_pieces(mut child: Child, size: usize, mut piece: impl FnMut(&[u8])) -> Result<(), String> {
    let mut stream = BufReader::with_capacity(1 << 20, child.stdout.take().ok_or("ffmpeg gave no output")?);
    let mut buffer = vec![0; size];
    while stream.read_exact(&mut buffer).is_ok() { piece(&buffer); }
    let status = child.wait().map_err(|error| error.to_string())?;
    if status.success() { Ok(()) } else { Err("ffmpeg could not decode the recording".into()) }
}

fn picture(file: &str, rate: f64) -> Result<Picture, String> {
    let mut picture = Picture::new(rate);
    let filter = format!("fps={rate},scale={WIDTH}:{HEIGHT}:flags=area,format=gray");
    in_pieces(decode(&["-i", file, "-map", "0:v:0", "-vf", &filter, "-f", "rawvideo"])?, WIDTH * HEIGHT, |frame| picture.push(frame))?;
    if picture.seconds() == 0.0 { return Err(format!("{file} has no frames")); }
    Ok(picture)
}

fn sound(file: &str) -> Result<Sound, String> {
    let mut sound = Sound::default();
    in_pieces(decode(&["-i", file, "-map", "0:a:0", "-ac", "1", "-ar", &RATE.to_string(), "-f", "f32le"])?, 4 * RATE / 100, |bytes| {
        sound.push(bytes.chunks_exact(4).map(|sample| f32::from_le_bytes([sample[0], sample[1], sample[2], sample[3]])));
    })?;
    Ok(sound)
}

pub fn read(file: &Path) -> Result<Recording, String> {
    let file = file.to_string_lossy();
    let (rate, has_sound) = about(&file)?;
    let (picture, sound) = std::thread::scope(|scope| {
        let heard = scope.spawn(|| has_sound.then(|| sound(&file)).transpose());
        (picture(&file, rate), heard.join().unwrap_or_else(|_| Err("reading the sound failed".into())))
    });
    Ok(Recording { picture: picture?, sound: sound?.filter(|sound| !sound.is_empty()) })
}

/// Saves the frame at `seconds` as a picture, or eight frames in a row side by side.
pub fn save_frame(file: &Path, seconds: f64, in_a_row: bool, to: &Path) -> Result<(), String> {
    let filter = if in_a_row { "select='lt(n,8)',scale=480:-2,tile=4x2" } else { "null" };
    let result = run_cmd(&tool("ffmpeg")?, &["-v", "error", "-nostdin", "-y", "-ss", &format!("{seconds:.3}"), "-i", &file.to_string_lossy(), "-frames:v", "1", "-vf", filter, &to.to_string_lossy()]);
    if result.code == 0 && to.is_file() { Ok(()) } else { Err(format!("cannot save the frame at {seconds:.1} s: {}", result.stderr.trim())) }
}

/// Draws the sound as a picture: time across, pitch up.
pub fn save_sound(file: &Path, to: &Path) -> Result<(), String> {
    let result = run_cmd(&tool("ffmpeg")?, &["-v", "error", "-nostdin", "-y", "-i", &file.to_string_lossy(), "-lavfi", "showspectrumpic=s=1200x400:legend=1", &to.to_string_lossy()]);
    if result.code == 0 { Ok(()) } else { Err(format!("cannot draw the sound: {}", result.stderr.trim())) }
}
