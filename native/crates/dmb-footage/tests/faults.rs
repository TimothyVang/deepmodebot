//! Each fault is planted in a made-up recording, next to play that only looks similar.

use dmb_footage::picture::{Picture, HEIGHT, WIDTH};
use dmb_footage::sound::{Sound, RATE};
use dmb_footage::{Fault, Kind};

const FPS: usize = 30;

/// Ground with texture that scrolls, so that something always moves.
fn ground(at: usize) -> Vec<u8> {
    (0..WIDTH * HEIGHT).map(|pixel| 90 + (((pixel % WIDTH + at) * 7 + pixel / WIDTH * 13) % 40) as u8).collect()
}

fn paint(frame: &mut [u8], (left, top, size): (usize, usize, usize), value: u8) {
    for row in top..(top + size).min(HEIGHT) {
        for column in left..(left + size).min(WIDTH) { frame[row * WIDTH + column] = value; }
    }
}

fn picture(seconds: usize, frame: impl Fn(usize) -> Vec<u8>) -> Vec<Fault> {
    let mut picture = Picture::new(FPS as f64);
    for at in 0..seconds * FPS { picture.push(&frame(at)); }
    picture.faults(2.0)
}

fn kinds(faults: &[Fault]) -> Vec<Kind> { faults.iter().map(|fault| fault.kind).collect() }

#[test]
fn play_with_fast_fighters_cuts_and_fades_has_no_fault() {
    let faults = picture(12, |at| {
        let mut frame = if at < 180 { ground(at) } else { ground(at * 3).iter().map(|value| value / 2 + 60).collect() };
        for fighter in 0..6 {
            let swings_per_second = 0.8 + 0.25 * fighter as f64;
            let swing = (at as f64 / FPS as f64 * swings_per_second * std::f64::consts::TAU).sin();
            let left = (60.0 + swing * 50.0) as usize + fighter;
            paint(&mut frame, (left, 20 + fighter * 9, 12), if fighter % 2 == 0 { 235 } else { 15 });
        }
        let fade = if (240..270).contains(&at) { 1.0 - (at - 240) as f64 / 60.0 } else { 1.0 };
        frame.iter().map(|value| (f64::from(*value) * fade) as u8).collect()
    });
    assert_eq!(faults, []);
}

#[test]
fn an_object_that_blinks_is_found_with_its_place() {
    let faults = picture(6, |at| {
        let mut frame = ground(at);
        if (60..120).contains(&at) && at % 4 < 2 { paint(&mut frame, (80, 45, 24), 240); }
        frame
    });
    assert_eq!(kinds(&faults), [Kind::Flicker], "{faults:?}");
    assert!((faults[0].start - 2.0).abs() < 0.2 && (faults[0].end - 4.0).abs() < 0.2, "{faults:?}");
    assert_eq!(faults[0].detail, "blinks at 50 to 65% across, 50 to 80% down");
}

#[test]
fn a_blink_that_happens_once_is_no_flicker() {
    let faults = picture(4, |at| {
        let mut frame = ground(at);
        if (40..50).contains(&at) { paint(&mut frame, (80, 45, 24), 240); }
        frame
    });
    assert_eq!(faults, []);
}

#[test]
fn one_wrong_frame_is_a_flash_and_a_cut_is_not() {
    let faults = picture(4, |at| match at {
        50 => vec![200; WIDTH * HEIGHT],
        80.. => ground(at).iter().map(|value| value + 60).collect(),
        _ => ground(at),
    });
    assert_eq!(kinds(&faults), [Kind::Flash], "{faults:?}");
    assert!((faults[0].start - 50.0 / 30.0).abs() < 0.01);
}

#[test]
fn a_frozen_picture_and_a_black_one_are_told_apart() {
    let faults = picture(12, |at| match at {
        60..150 => ground(60),
        200..300 => vec![2; WIDTH * HEIGHT],
        _ => ground(at),
    });
    assert_eq!(kinds(&faults), [Kind::Freeze, Kind::Black], "{faults:?}");
    assert!((faults[0].end - faults[0].start - 3.0).abs() < 0.1);
    assert!((faults[1].end - faults[1].start - 100.0 / 30.0).abs() < 0.1);
}

fn sound(seconds: usize, sample: impl Fn(f64) -> f32) -> Vec<Fault> {
    let mut sound = Sound::default();
    sound.push((0..seconds * RATE).map(|at| sample(at as f64 / RATE as f64)));
    sound.faults(1.0, seconds as f64)
}

#[test]
fn sound_that_ends_before_the_picture_is_silence_and_an_empty_track_is_empty() {
    let mut sound = Sound::default();
    assert!(sound.is_empty());
    sound.push((0..2 * RATE).map(|at| tone(at as f64 / RATE as f64, 0.5)));
    assert_eq!(sound.faults(1.0, 2.5), []);
    let faults = sound.faults(1.0, 5.0);
    assert_eq!(kinds(&faults), [Kind::Silence]);
    assert!((faults[0].start - 2.0).abs() < 0.05 && (faults[0].end - 5.0).abs() < 0.05, "{faults:?}");
}

#[test]
fn what_sounds_after_the_picture_ended_is_no_fault() {
    let mut sound = Sound::default();
    sound.push((0..8 * RATE).map(|at| match at / RATE { 0..=1 => tone(at as f64 / RATE as f64, 0.5), 2..=5 => 0.0, _ => 1.0 }));
    assert_eq!(kinds(&sound.faults(1.0, 2.0)), []);
    assert_eq!(kinds(&sound.faults(1.0, 8.0)), [Kind::Silence, Kind::Clipping]);
}

fn tone(time: f64, loud: f64) -> f32 { ((time * 440.0 * std::f64::consts::TAU).sin() * loud) as f32 }

#[test]
fn silence_and_clipping_are_heard_and_loud_music_is_not_a_fault() {
    assert_eq!(sound(4, |time| tone(time, 0.98)), []);
    assert_eq!(sound(4, |time| if (1.0..1.8).contains(&time) { 0.0 } else { tone(time, 0.3) }), [], "a short pause is fine");
    let quiet = sound(4, |time| if (1.0..2.5).contains(&time) { 0.0 } else { tone(time, 0.3) });
    assert_eq!(kinds(&quiet), [Kind::Silence]);
    assert!((quiet[0].start - 1.0).abs() < 0.05 && (quiet[0].end - 2.5).abs() < 0.05, "{quiet:?}");
    let cut = sound(4, |time| if time > 3.0 { tone(time, 1.6).clamp(-1.0, 1.0) } else { tone(time, 0.5) });
    assert_eq!(kinds(&cut), [Kind::Clipping]);
    assert!((cut[0].start - 3.0).abs() < 0.05, "{cut:?}");
}
