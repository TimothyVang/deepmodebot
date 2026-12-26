use serde_json::{json, Value};

const N: usize = 624;
const M: usize = 397;
const RESAMPLES: usize = 2000;
const ONE: i128 = 1 << 54;
const THIRD: i128 = ONE / 3;

struct BootstrapRandom {
    words: [u32; N],
    next: usize,
}

impl BootstrapRandom {
    fn new(seed: u64) -> Self {
        let key = [seed as u32, (seed >> 32) as u32];
        let key = &key[..if key[1] == 0 { 1 } else { 2 }];
        let mut words = [0u32; N];
        words[0] = 19650218;
        for i in 1..N {
            let previous = words[i - 1];
            words[i] = (previous ^ (previous >> 30))
                .wrapping_mul(1812433253)
                .wrapping_add(i as u32);
        }
        let mut i = 1;
        for j in 0..N {
            let index = j % key.len();
            let previous = words[i - 1];
            words[i] = (words[i] ^ (previous ^ (previous >> 30)).wrapping_mul(1664525))
                .wrapping_add(key[index])
                .wrapping_add(index as u32);
            i = advance_seed(&mut words, i);
        }
        for _ in 0..N - 1 {
            let previous = words[i - 1];
            words[i] = (words[i] ^ (previous ^ (previous >> 30)).wrapping_mul(1566083941))
                .wrapping_sub(i as u32);
            i = advance_seed(&mut words, i);
        }
        words[0] = 0x8000_0000;
        Self { words, next: N }
    }

    fn word(&mut self) -> u32 {
        if self.next == N {
            for i in 0..N {
                let bits = (self.words[i] & 0x8000_0000) | (self.words[(i + 1) % N] & 0x7fff_ffff);
                self.words[i] = self.words[(i + M) % N]
                    ^ (bits >> 1)
                    ^ if bits & 1 == 0 { 0 } else { 0x9908_b0df };
            }
            self.next = 0;
        }
        let mut x = self.words[self.next];
        self.next += 1;
        x ^= x >> 11;
        x ^= (x << 7) & 0x9d2c_5680;
        x ^= (x << 15) & 0xefc6_0000;
        x ^ (x >> 18)
    }

    fn below(&mut self, upper: u32) -> usize {
        let shift = upper.leading_zeros();
        loop {
            let value = self.word() >> shift;
            if value < upper {
                return value as usize;
            }
        }
    }

    fn index(&mut self, len: usize) -> usize {
        let high = u64::from(self.word() >> 5);
        let low = u64::from(self.word() >> 6);
        let unit = ((high << 26) | low) as f64 * (1.0 / (1u64 << 53) as f64);
        (unit * len as f64) as usize
    }
}

fn advance_seed(words: &mut [u32; N], i: usize) -> usize {
    if i + 1 == N {
        words[0] = words[N - 1];
        1
    } else {
        i + 1
    }
}

fn mean(total: i128, count: usize) -> f64 {
    let numerator = total.unsigned_abs();
    if numerator == 0 {
        return 0.0;
    }
    let denominator = count as u128;
    let mut exponent = denominator.leading_zeros() as i32 - numerator.leading_zeros() as i32;
    let below = if exponent >= 0 {
        numerator < (denominator << exponent)
    } else {
        (numerator << -exponent) < denominator
    };
    exponent -= i32::from(below);
    let shift = 52 - exponent;
    let (n, d) = if shift >= 0 {
        (numerator << shift, denominator)
    } else {
        (numerator, denominator << -shift)
    };
    let (significand, remainder) = (n / d, n % d);
    let round_up =
        remainder > d - remainder || (remainder == d - remainder && significand & 1 != 0);
    let magnitude = (significand + u128::from(round_up)) as f64 * 2f64.powi(-54 - shift);
    if total < 0 {
        -magnitude
    } else {
        magnitude
    }
}

fn seed_magnitude(seed: &Value) -> Result<u64, String> {
    seed.as_u64()
        .or_else(|| seed.as_i64().map(i64::unsigned_abs))
        .ok_or_else(|| "impact seed must be a 64-bit integer".into())
}

pub(crate) fn assignments(tasks: &[Value], seed: &Value) -> Result<Value, String> {
    let mut rng = BootstrapRandom::new(seed_magnitude(seed)?);
    let mut tasks = tasks
        .iter()
        .map(|task| task.as_str().ok_or("expected task ID"))
        .collect::<Result<Vec<_>, _>>()?;
    tasks.sort_unstable();
    let mut pairs: Vec<_> = (1..=3)
        .flat_map(|trial| tasks.iter().map(move |&task| (task, trial)))
        .collect();
    if pairs.len() > u32::MAX as usize {
        return Err("too many impact trial pairs".into());
    }
    for i in (1..pairs.len()).rev() {
        pairs.swap(i, rng.below((i + 1) as u32));
    }
    let arms = ["baseline", "candidate"];
    let mut rows = Vec::with_capacity(pairs.len() * 2);
    for (task, trial) in pairs {
        let first = rng.below(2);
        let _ = rng.below(1);
        for arm in [arms[first], arms[1 - first]] {
            rows.push(json!({"attempt":format!("a{:03}", rows.len() + 1),"task":task,"trial":trial,"arm":arm}));
        }
    }
    Ok(Value::Array(rows))
}

pub(crate) fn paired_delta(differences: &[i64], seed: &Value) -> Result<Value, String> {
    let seed = seed_magnitude(seed)?;
    if differences.is_empty() {
        return Err("impact bootstrap requires at least one task".into());
    }
    let population = differences
        .iter()
        .map(|&delta| match delta {
            -3 => Ok(-ONE),
            -2..=2 => Ok(i128::from(delta) * THIRD),
            3 => Ok(ONE),
            _ => Err("impact bootstrap requires three trials per task and arm"),
        })
        .collect::<Result<Vec<_>, _>>()?;
    let len = population.len();
    let mut random = BootstrapRandom::new(seed);
    let mut samples = [0i128; RESAMPLES];
    for sample in &mut samples {
        *sample = (0..len).map(|_| population[random.index(len)]).sum();
    }
    samples.sort_unstable();
    Ok(json!({"pass_rate_delta":mean(population.iter().sum(), len),
        "task_bootstrap_95":[mean(samples[49], len), mean(samples[1949], len)]}))
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn impact_bootstrap_assignments_match_python_seeded_shuffle() {
        let rows = assignments(&[json!("b"), json!("a")], &json!(7)).unwrap();
        let rows = rows.as_array().unwrap();
        let expected = [
            ("a", 3, "baseline"),
            ("a", 3, "candidate"),
            ("a", 1, "candidate"),
            ("a", 1, "baseline"),
            ("b", 3, "baseline"),
            ("b", 3, "candidate"),
            ("b", 2, "baseline"),
            ("b", 2, "candidate"),
            ("b", 1, "candidate"),
            ("b", 1, "baseline"),
            ("a", 2, "baseline"),
            ("a", 2, "candidate"),
        ];
        assert_eq!(rows, &expected.iter().enumerate().map(|(i,(task,trial,arm))|
            json!({"attempt":format!("a{:03}",i+1),"task":task,"trial":trial,"arm":arm})).collect::<Vec<_>>());
    }

    #[test]
    fn impact_bootstrap_reproduces_seeded_python_intervals() {
        let differences = [-3, 0, 2, 1, -1, 3, -2, 0, 1];
        for (seed, lower) in [
            (json!(0), -0.37037037037037035),
            (json!(7), -0.3333333333333333),
            (json!(-7), -0.3333333333333333),
            (json!(4294967311u64), -0.37037037037037035),
            (json!(u64::MAX), -0.3333333333333333),
        ] {
            assert_eq!(
                paired_delta(&differences, &seed).unwrap(),
                json!({
                    "pass_rate_delta":0.037037037037037035,
                    "task_bootstrap_95":[lower,0.4074074074074074]
                }),
                "seed {seed}"
            );
        }
    }
}
