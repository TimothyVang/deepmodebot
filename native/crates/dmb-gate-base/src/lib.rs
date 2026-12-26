pub mod changes;
pub mod skill_check;
pub mod testing;
pub mod util;
pub mod worker_gate;

#[cfg(test)]
mod tests {
    use super::util;

    #[test]
    fn sha256_matches_nist_vectors() {
        assert_eq!(
            util::sha256_hex(b""),
            "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"
        );
        assert_eq!(
            util::sha256_hex(b"abc"),
            "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad"
        );
    }

    #[test]
    fn parallel_map_preserves_order_across_threads() {
        let input: Vec<usize> = (0..256).collect();
        let out = util::parallel_map(&input, |x| x * x + 1);
        let expected: Vec<usize> = input.iter().map(|x| x * x + 1).collect();
        assert_eq!(out, expected);
    }

    #[test]
    fn glob_match_works_for_boundaries() {
        assert!(util::glob_match("ui/*", "ui/view.py"));
        assert!(util::glob_match("plugins/**/*.py", "plugins/a/b/c.py"));
        assert!(!util::glob_match("ui/*", "core/view.py"));
    }
}
