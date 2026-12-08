//! ITZBINAR BENCHMARK (F11): what each of the title's heavy graphics
//! options costs on this PC, measured in the game.
//!
//! The player stands still. The benchmark times the title's frames with
//! the options as they are (A), then, one option at a time, with that
//! option at its other end (B: the lowest choice, or the highest when it
//! already is the lowest; a distance scale at half), then as they are
//! again (A). An option's cost is B's median frame time against the mean
//! of the A windows on either side of it, so a scene that drifts (traffic,
//! the time of day) weighs on both. A window starts once the change has
//! settled and the pipelines it asked for are made. Every option is put
//! back as it was; nothing is written to the settings file.
//!
//! The report goes to `logs\itzbinar-bench.json` (and a copy with the
//! time in its name) for the ITZBINAR launcher, which builds a preset from
//! it, and its top lines to the screen and the log.

use std::fmt::Write as _;
use std::sync::atomic::{AtomicBool, Ordering};
use std::time::{Duration, Instant};

use larp_gpu::benchclock;
use larp_gpu::overlay::Tone;

use crate::settings;

/// The options tried, heaviest first by what they usually cost.
pub const CANDIDATES: &[&str] = &[
    "rt_directional_shadows",
    "rt_local_shadows",
    "rt_dynamic_shadows",
    "rt_lod_light_shadows",
    "bvh_quality",
    "volumetrics_quality",
    "lighting_quality",
    "ssro_sample_count",
    "directional_screen_space_shadow_quality",
    "shadow_long_shadows",
    "shadow_grass_shadows",
    "shadow_particle_shadows",
    "shadow_alpha_shadow_quality",
    "world_height_shadow_quality",
    "water_quality",
    "water_reflection_ssr",
    "particle_quality",
    "tessellation",
    "tree_quality",
    "pom_quality",
    "grass_lod",
    "object_detail_distance",
    "vrs_enabled",
    "async_compute_enabled",
];

/// Options whose choices are a distance scale: tried at half, not at the lowest.
const SCALES: &[&str] = &["grass_lod", "object_detail_distance"];

/// How long a change is given before its window (and at most how much
/// longer while pipelines are still being made for it).
const SETTLE: Duration = Duration::from_millis(2000);
const SETTLE_MORE: Duration = Duration::from_millis(5000);
/// A window's length.
const MEASURE: Duration = Duration::from_millis(3000);
/// Pipelines still queued that count as settled.
const SETTLED_QUEUE: u64 = 32;
/// Two A windows further apart than this share of their mean: the scene
/// moved, the option's figure is marked unsure.
const NOISY_SHARE: f64 = 0.08;

static RUNNING: AtomicBool = AtomicBool::new(false);
static STOP: AtomicBool = AtomicBool::new(false);

/// F11 was pressed: starts the benchmark, or stops the one running.
pub fn key() {
    if RUNNING.load(Ordering::Acquire) {
        STOP.store(true, Ordering::Release);
        return;
    }
    if RUNNING.swap(true, Ordering::AcqRel) {
        return;
    }
    STOP.store(false, Ordering::Release);
    let spawned = std::thread::Builder::new().name("itzbinar-bench".into()).spawn(|| {
        run();
        RUNNING.store(false, Ordering::Release);
    });
    if spawned.is_err() {
        RUNNING.store(false, Ordering::Release);
    }
}

/// The pick an option is tried at, from the choice in effect: the lowest,
/// the highest when it already is the lowest, or for a scale the choice
/// nearest half of it. `None` when there is nothing else to try.
pub fn trial_pick(choices: &[(&str, f64)], current: Option<usize>, scale: bool) -> Option<usize> {
    if choices.len() < 2 {
        return None;
    }
    let cur = current.unwrap_or(choices.len() - 1);
    let pick = if scale {
        let half = choices[cur].1 / 2.0;
        (0..choices.len()).min_by(|&a, &b| (choices[a].1 - half).abs().total_cmp(&(choices[b].1 - half).abs()))?
    } else if cur == 0 {
        choices.len() - 1
    } else {
        0
    };
    (pick != cur).then_some(pick)
}

/// A window's figure: the median frame time (ms) of its frames past the
/// first tenth, or `None` with fewer than 20 frames.
pub fn median_ms(times: &[f32]) -> Option<f64> {
    if times.len() < 20 {
        return None;
    }
    let mut kept: Vec<f32> = times[times.len() / 10..].to_vec();
    kept.sort_by(f32::total_cmp);
    let n = kept.len();
    Some(if n % 2 == 1 {
        f64::from(kept[n / 2])
    } else {
        (f64::from(kept[n / 2 - 1]) + f64::from(kept[n / 2])) / 2.0
    })
}

/// One option's result.
#[derive(Debug, Clone, PartialEq)]
pub struct Trial {
    pub key: &'static str,
    pub label: &'static str,
    pub current: String,
    pub tried: String,
    /// The A windows' mean and the B window's median, ms.
    pub base_ms: f64,
    pub trial_ms: f64,
    /// Frame time the tried choice saves (negative: it costs more).
    pub saved_ms: f64,
    /// The A windows disagreed by more than [`NOISY_SHARE`].
    pub unsure: bool,
    /// Pipelines made during the B window (a cost of the change itself).
    pub compiled: u64,
}

/// An option's figures from its A windows on either side and its B window.
pub fn judge(before: f64, after: f64, trial: f64) -> (f64, f64, bool) {
    let base = (before + after) / 2.0;
    let unsure = (before - after).abs() > base * NOISY_SHARE;
    (base, base - trial, unsure)
}

/// The report the launcher reads.
pub fn report_json(baseline_ms: f64, busy: Option<f64>, trials: &[Trial], stopped: bool, unix: u64) -> String {
    let bound = match busy {
        Some(b) if b >= 85.0 => "gpu",
        Some(_) => "cpu",
        None => "unknown",
    };
    let num = |v: f64| if v.is_finite() { format!("{v:.3}") } else { "null".to_owned() };
    let mut s = String::new();
    let _ = write!(
        s,
        "{{\n  \"format\": \"itzbinar-bench\",\n  \"version\": 1,\n  \"time\": {unix},\n  \"stopped\": {stopped},\n  \"baseline_ms\": {},\n  \"baseline_fps\": {},\n  \"gpu_busy\": {},\n  \"bound\": \"{bound}\",\n  \"results\": [",
        num(baseline_ms),
        num(1000.0 / baseline_ms.max(0.001)),
        busy.map_or("null".to_owned(), num),
    );
    for (i, t) in trials.iter().enumerate() {
        let _ = write!(
            s,
            "{}\n    {{\"key\": \"{}\", \"label\": \"{}\", \"current\": \"{}\", \"tried\": \"{}\", \"base_ms\": {}, \"trial_ms\": {}, \"saved_ms\": {}, \"unsure\": {}, \"compiled\": {}}}",
            if i == 0 { "" } else { "," },
            t.key,
            t.label.replace('"', "'"),
            t.current,
            t.tried,
            num(t.base_ms),
            num(t.trial_ms),
            num(t.saved_ms),
            t.unsure,
            t.compiled
        );
    }
    s.push_str("\n  ]\n}\n");
    s
}

/// Sleeps `d`, waking to see whether the player stopped the benchmark.
fn wait(d: Duration) -> bool {
    let end = Instant::now() + d;
    while Instant::now() < end {
        if STOP.load(Ordering::Acquire) {
            return false;
        }
        std::thread::sleep(Duration::from_millis(50));
    }
    true
}

/// Gives a change its time, and more while its pipelines are made.
fn settle() -> bool {
    if !wait(SETTLE) {
        return false;
    }
    let end = Instant::now() + SETTLE_MORE;
    while benchclock::pipelines_waiting() > SETTLED_QUEUE && Instant::now() < end {
        if !wait(Duration::from_millis(200)) {
            return false;
        }
    }
    true
}

/// One window: the median frame time, the card's busy share, the
/// pipelines made meanwhile.
fn measure() -> Option<(f64, Option<f64>, u64)> {
    let made = benchclock::pipelines_made();
    benchclock::start();
    let finished = wait(MEASURE);
    let m = benchclock::stop();
    if !finished {
        return None;
    }
    let busy = (!m.busy.is_empty()).then(|| m.busy.iter().map(|&b| f64::from(b)).sum::<f64>() / m.busy.len() as f64);
    Some((median_ms(&m.times)?, busy, benchclock::pipelines_made().saturating_sub(made)))
}

fn status(step: usize, of: usize, what: &str) {
    benchclock::show(&[
        (format!("ITZBINAR BENCHMARK  {step}/{of}"), Tone::Heading),
        ("Stand still. Do not move the camera.".to_owned(), Tone::Text),
        (format!("Measuring: {what}"), Tone::Value),
        ("F11 stops (everything is put back)".to_owned(), Tone::Dim),
    ]);
}

fn run() {
    if !settings::live() {
        say(&["ITZBINAR BENCHMARK", "Not available: the title's settings cannot change while it runs."]);
        return;
    }
    let opts = settings::bench_options(CANDIDATES);
    let plan: Vec<_> = opts
        .iter()
        .filter_map(|o| {
            let pick = trial_pick(&o.choices, o.current, SCALES.contains(&o.key))?;
            Some((o, pick))
        })
        .collect();
    if plan.is_empty() {
        say(&["ITZBINAR BENCHMARK", "Nothing to try yet: start it once you are in the world."]);
        return;
    }
    tracing::info!(options = plan.len(), "bench: ITZBINAR BENCHMARK started");
    let of = plan.len() + 1;
    status(0, of, "the game as it is");
    let mut trials = Vec::new();
    let mut busy_all = Vec::new();
    let mut stopped = false;
    let first = settle().then(measure).flatten();
    let Some((mut before, busy, _)) = first else {
        hide_after_stop();
        return;
    };
    busy_all.extend(busy);
    let baseline = before;
    for (i, (o, pick)) in plan.iter().enumerate() {
        status(i + 1, of, o.label);
        let text = |p: Option<usize>| p.map_or("default".to_owned(), |p| o.choices[p].0.to_owned());
        if !settings::bench_set(o.key, Some(*pick)) {
            continue;
        }
        let tried = settle().then(measure).flatten();
        // Put back before anything else, stopped or not.
        settings::bench_set(o.key, o.running);
        let Some((trial_ms, _, compiled)) = tried else {
            stopped = true;
            break;
        };
        let Some((after, busy, _)) = settle().then(measure).flatten() else {
            stopped = true;
            break;
        };
        busy_all.extend(busy);
        let (base_ms, saved_ms, unsure) = judge(before, after, trial_ms);
        tracing::info!(
            key = o.key,
            tried = %text(Some(*pick)),
            base_ms,
            trial_ms,
            saved_ms,
            unsure,
            compiled,
            "bench: option measured"
        );
        trials.push(Trial {
            key: o.key,
            label: o.label,
            current: o.current.map_or("default".to_owned(), |c| o.choices[c].0.to_owned()),
            tried: text(Some(*pick)),
            base_ms,
            trial_ms,
            saved_ms,
            unsure,
            compiled,
        });
        before = after;
    }
    let busy = (!busy_all.is_empty()).then(|| busy_all.iter().sum::<f64>() / busy_all.len() as f64);
    let unix = std::time::SystemTime::now()
        .duration_since(std::time::UNIX_EPOCH)
        .map_or(0, |d| d.as_secs());
    let json = report_json(baseline, busy, &trials, stopped, unix);
    let dir = std::env::current_dir().unwrap_or_default().join("logs");
    let _ = std::fs::create_dir_all(&dir);
    let written = std::fs::write(dir.join("itzbinar-bench.json"), &json).is_ok();
    let _ = std::fs::write(dir.join(format!("itzbinar-bench-{unix}.json")), &json);
    tracing::info!(written, options = trials.len(), stopped, baseline_ms = baseline, ?busy, "bench: ITZBINAR BENCHMARK done");
    show_result(baseline, busy, &trials, stopped, written);
}

fn say(lines: &[&str]) {
    let rows: Vec<_> = lines
        .iter()
        .enumerate()
        .map(|(i, l)| ((*l).to_owned(), if i == 0 { Tone::Heading } else { Tone::Text }))
        .collect();
    benchclock::show(&rows);
    std::thread::sleep(Duration::from_secs(6));
    benchclock::hide();
}

fn hide_after_stop() {
    say(&["ITZBINAR BENCHMARK", "Stopped. Every option is as it was."]);
}

fn show_result(baseline: f64, busy: Option<f64>, trials: &[Trial], stopped: bool, written: bool) {
    let mut sorted: Vec<&Trial> = trials.iter().collect();
    sorted.sort_by(|a, b| b.saved_ms.total_cmp(&a.saved_ms));
    let mut lines = vec![(
        format!(
            "ITZBINAR BENCHMARK {}  {:.1} ms ({:.0} fps)",
            if stopped { "(stopped)" } else { "done" },
            baseline,
            1000.0 / baseline.max(0.001)
        ),
        Tone::Heading,
    )];
    match busy {
        Some(b) if b < 85.0 => lines.push((format!("Card busy {b:.0}%: the processor holds the frame rate back"), Tone::Later)),
        Some(b) => lines.push((format!("Card busy {b:.0}%: the graphics hold the frame rate back"), Tone::Text)),
        None => {}
    }
    for t in sorted.iter().take(8) {
        lines.push((
            format!(
                "{:<30} {:>6} {:+5.1} ms{}",
                t.label.chars().take(30).collect::<String>(),
                t.tried,
                -t.saved_ms,
                if t.unsure { " ?" } else { "" }
            ),
            if t.saved_ms >= 1.0 { Tone::Now } else { Tone::Dim },
        ));
    }
    lines.push((
        if written {
            "Saved: logs\\itzbinar-bench.json  (open ITZBINAR > Benchmark)".to_owned()
        } else {
            "The report could not be saved in the logs folder.".to_owned()
        },
        Tone::Dim,
    ));
    benchclock::show(&lines);
    let _ = wait(Duration::from_secs(25));
    benchclock::hide();
}

#[cfg(test)]
mod tests {
    use super::*;

    const Q: &[(&str, f64)] = &[("low", 0.0), ("medium", 1.0), ("high", 2.0), ("ultra", 3.0)];
    const S: &[(&str, f64)] = &[("off", 0.0), ("on", 1.0)];
    const D: &[(&str, f64)] = &[("0.25", 0.25), ("0.5", 0.5), ("0.75", 0.75), ("1", 1.0), ("1.5", 1.5), ("2", 2.0), ("4", 4.0)];

    #[test]
    fn trials_go_to_the_other_end_or_half_a_scale() {
        assert_eq!(trial_pick(Q, Some(2), false), Some(0));
        assert_eq!(trial_pick(Q, Some(0), false), Some(3));
        assert_eq!(trial_pick(Q, None, false), Some(0));
        assert_eq!(trial_pick(S, Some(1), false), Some(0));
        assert_eq!(trial_pick(S, Some(0), false), Some(1));
        assert_eq!(trial_pick(D, Some(3), true), Some(1));
        assert_eq!(trial_pick(D, Some(0), true), None);
        assert_eq!(trial_pick(&[("only", 1.0)], Some(0), false), None);
    }

    #[test]
    fn median_skips_the_first_tenth_and_needs_twenty_frames() {
        assert_eq!(median_ms(&[16.0; 19]), None);
        let mut t = vec![100.0f32; 3];
        t.extend([16.0f32; 27]);
        assert_eq!(median_ms(&t), Some(16.0));
        let t: Vec<f32> = (0..40).map(|i| if i < 4 { 500.0 } else { 10.0 + (i % 2) as f32 }).collect();
        assert_eq!(median_ms(&t), Some(10.5));
    }

    #[test]
    fn judge_weighs_both_sides_and_marks_a_moving_scene() {
        let (base, saved, unsure) = judge(32.0, 34.0, 27.0);
        assert!((base - 33.0).abs() < 1e-9 && (saved - 6.0).abs() < 1e-9 && !unsure);
        assert!(judge(30.0, 36.0, 30.0).2);
    }

    #[test]
    fn report_is_json_the_launcher_reads() {
        let t = Trial {
            key: "rt_local_shadows",
            label: "Ray-traced \"local\" shadows",
            current: "high".into(),
            tried: "low".into(),
            base_ms: 33.0,
            trial_ms: 27.0,
            saved_ms: 6.0,
            unsure: false,
            compiled: 3,
        };
        let j = report_json(33.0, Some(95.0), &[t.clone(), t], false, 7);
        assert!(j.contains("\"format\": \"itzbinar-bench\""));
        assert!(j.contains("\"bound\": \"gpu\""));
        assert!(j.contains("\"saved_ms\": 6.000"));
        assert!(j.contains("Ray-traced 'local' shadows"));
        assert_eq!(j.matches("\"key\"").count(), 2);
        assert!(report_json(f64::NAN, None, &[], true, 0).contains("\"gpu_busy\": null"));
    }
}
