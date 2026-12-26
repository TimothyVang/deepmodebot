use std::env;
use std::process::ExitCode;

fn main() -> ExitCode {
    let args: Vec<String> = env::args().skip(1).collect();
    dmb_gate_ci::BEFORE_WORK.get_or_init(|| || dmb_core::load::hold_for_process("gate ci"));
    dmb_gate::run_cli(&args)
}
