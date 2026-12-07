# Music Beat Sync & Studio Sound Design

Synthesized from verified `librosa/librosa` (ISC) signal-processing practice and `Vincentwei1021/video-shotcraft` (Apache-2.0) beat-sync production methodology.

## 1. Iron Law: Music First, Float Seconds Until Final Frame Rounding

- When the user provides or locks a BGM track, **measure and verify the beat grid BEFORE writing the storyboard**.
- Store every timestamp in **floating-point seconds** throughout analysis (`analysis/beat_data.json`). Convert to integer frames (`beatF(n) = Math.round((t0 + n * T) * fps)`) ONLY at the final Remotion / render boundary so rounding error never compounds across scenes.
- When durations do not fit cleanly on bars, adjust motion holds or shot lengths — never truncate user copy.

## 2. Least-Squares Beat-Grid Fitting (Never Trust Raw `tempo`)

Raw `librosa.beat.beat_track` scalar tempo can drift `2%+` from true machine BPM, causing cuts 45 seconds in to miss by half a second. Fit a straight line `t_i = t0 + i * T` across the full beat array:

1. **Separate drums first on dense mixes:** run `librosa.effects.hpss(y)` to isolate the percussive component (or Demucs drum stem on vocal/bass-heavy tracks). Run all beat and onset detection on the percussive stem.
2. **Fit linear grid:** solve least-squares `[i, 1] * [T, t0]^T = beats`, giving `bpm = 60.0 / T` and `residual = beats - (t0 + i * T)`.
3. **Disambiguate 0.5x / 1x / 2x tempo:** beat trackers frequently double or halve tempo (70 vs 140 BPM). Score `0.5x`, `1x`, and `2x` candidate grids against actual kick hits — under the true grid, kicks land predominantly on integer beats, not half-beats.
4. **Acceptance gates before storyboarding:**
   - `match >= 98%` of grid beats align to real percussive transients
   - `mean_abs_ms < 10 ms` (max residual `<= +-15 ms`, within half a frame at 30 fps)
   - `drift < 5 ms` cumulative across the track (if higher, segment the track by tempo sections and fit piecewise `t0 / T`)
   - Beat `0` lands on a real musical attack.
5. **Persist audit artifacts:** write `analysis/beat_data.json` (`bpm`, `t0`, `T`, `beats[]`, `hits[{t, s, k}]`, `rms[]`, `sections[]`) and `analysis/grid_drift.json` (candidate scores and winning grid rationale).

## 3. Three-Band Drum Transient Taxonomy

Filter the percussive stem with 4th-order Butterworth bandpass filters (`scipy.signal.butter` + `sosfilt`) and measure `librosa.onset.onset_strength` per band:

| Drum Class | Frequency Band | Visual Role in Motion Graphics |
| --- | --- | --- |
| **Kick** | `40–160 Hz` | Hero impact / slam / dramatic scale punch. **Candidate pool only — pick ONLY the top 2–3 strongest integer-beat kicks for full-frame impacts** (hook, climax, resolve). Never punch the camera on every kick (causes viewer motion sickness). |
| **Snare** | `150–500 Hz` body + `1–3 kHz` crack | Scene cuts, layout swaps, card flips, flash switches ("change to a new thing"). |
| **Hi-hat** | `6–14 kHz` | Micro-motion density envelope — busy hi-hat sections support layered micro-motion; sparse/breakdown sections pull back to 1–2 layers and give brand/copy breathing room. |

Pair with `librosa.feature.rms` to map track energy sections (intro, build, drop, breakdown, outro) so the storyboard energy curve tracks the music structure instead of fighting it.

## 4. Sound Design, SFX Timing & Dual Delivery

- **Three audio layers:** (1) quiet ambience/bed, (2) tactile visible-action foley (clicks, paper, mechanical switches, whooshes, riser -> impact -> resolve), (3) licensed or user-supplied BGM. Avoid cheesy synthetic bleeps unless the story specifically shows a system alert.
- **SFX peak at `+1 frame` after picture:** audio hitting on or before the visual frame reads as early; landing peak energy 1 frame after the visual contact feels locked and punchy.
- **Bound long SFX clips explicitly:** any SFX sample `> 5 s` must carry an explicit `durationInFrames` cap so tails never bleed into the next shot.
- **Verify rendered loudness (not Studio preview):** Remotion preview clamps gain at `1.0` and hides quiet assets (`< -12 dBFS` peaks) under BGM. Normalize or boost SFX cleanly, verify zero clipping (`<= -1 dBTP`), and two-pass ffmpeg `loudnorm` master to **`-14 LUFS`, `<= -1 dBTP`**.
- **License-clean SFX sourcing:** prefer Freesound `CC0` (or `CC BY` with attribution manifest); store downloaded files inside the project (`public/audio/sfx/`) with source URL, author, exact license URL, SHA-256 hash, and peak/duration measurement; reject `BY-NC` or unknown licenses for commercial cuts.
- **Post-render cut-error verification:** extract the rendered audio + video cut frames, measure actual cut-to-beat delta, and verify `<= 3 frames` across all synced seams with zero systematic one-directional codec offset (separate `SOURCE_BEAT0` from measured output mux offset).
- **Dual delivery on every BGM cut:** export BOTH (a) full master with BGM + SFX and (b) identical-timeline **SFX-only (no-BGM)** cut so the team can swap music without re-rendering video.
