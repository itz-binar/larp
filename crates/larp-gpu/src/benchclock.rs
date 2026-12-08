//! The ITZBINAR benchmark's clock (`larp_hle::bench`): the title's frame
//! times while a window is open, and what the benchmark shows at the top
//! of the screen. The benchmark itself, which changes the title's
//! settings one by one, is the HLE crate's.

use std::sync::Mutex;
use std::sync::atomic::{AtomicBool, Ordering};
use std::time::Instant;

use crate::overlay::{Band, Panel, Row, Span, Tone};

/// A window is open: [`frame`] keeps the times.
static ON: AtomicBool = AtomicBool::new(false);

struct Window {
    last: Option<Instant>,
    times: Vec<f32>,
    /// The card's busy share (percent) at each of the window's seconds
    /// that had one.
    busy: Vec<f32>,
    busy_seen: u32,
}

static WINDOW: Mutex<Window> = Mutex::new(Window { last: None, times: Vec::new(), busy: Vec::new(), busy_seen: u32::MAX });

fn window() -> std::sync::MutexGuard<'static, Window> {
    WINDOW.lock().unwrap_or_else(|e| e.into_inner())
}

/// Opens a window: frames from the next on are timed.
pub fn start() {
    let mut w = window();
    w.last = None;
    w.times.clear();
    w.busy.clear();
    w.busy_seen = crate::overlay::perf::busy_bits();
    ON.store(true, Ordering::Release);
}

/// What a window measured.
#[derive(Debug, Clone, Default, PartialEq)]
pub struct Measured {
    /// Each frame's time, milliseconds, in order.
    pub times: Vec<f32>,
    /// The card's busy share, percent, at the window's seconds (empty when
    /// the layer does not know it).
    pub busy: Vec<f32>,
}

/// Closes the window and gives what it measured.
pub fn stop() -> Measured {
    ON.store(false, Ordering::Release);
    let mut w = window();
    Measured { times: std::mem::take(&mut w.times), busy: std::mem::take(&mut w.busy) }
}

/// One of the title's frames reached the host's present.
pub(crate) fn frame() {
    if !ON.load(Ordering::Acquire) {
        return;
    }
    let now = Instant::now();
    let mut w = window();
    if let Some(last) = w.last {
        let ms = now.duration_since(last).as_secs_f32() * 1000.0;
        w.times.push(ms);
    }
    w.last = Some(now);
    let bits = crate::overlay::perf::busy_bits();
    if bits != w.busy_seen {
        w.busy_seen = bits;
        let busy = f32::from_bits(bits);
        if busy.is_finite() {
            w.busy.push(busy);
        }
    }
}

/// Host pipelines queued and not made yet.
pub fn pipelines_waiting() -> u64 {
    crate::pipeline::making()
}

/// Host pipelines made or loaded since the start.
pub fn pipelines_made() -> u64 {
    let [made, loaded, ..] = crate::pipeline::host_counts();
    made + loaded
}

/// Shows the benchmark's lines at the top of the screen: the first as the
/// title row, the others under it, each with its colour.
pub fn show(lines: &[(String, Tone)]) {
    let columns = lines
        .iter()
        .map(|(t, _)| larp_core::i18n::display_width(t) as u16 + 2)
        .max()
        .unwrap_or(20)
        .max(36);
    let rows = lines
        .iter()
        .enumerate()
        .map(|(i, (text, tone))| Row {
            band: if i == 0 { Band::Title } else { Band::Plain },
            spans: vec![Span { column: 1, text: text.clone(), tone: *tone }],
        })
        .collect();
    crate::overlay::show_at_top(Panel { columns, rows });
}

/// Takes the benchmark's lines away.
pub fn hide() {
    crate::overlay::hide_top();
}
