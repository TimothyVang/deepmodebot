// Windows version metadata for dmb.exe. Code signing requires product name and version on every
// signed binary, and unsigned executables without it score higher on Defender's ML heuristics.
fn main() {
    println!("cargo:rerun-if-changed=build.rs");
    if std::env::var("CARGO_CFG_TARGET_OS").as_deref() != Ok("windows") {
        return;
    }
    let mut res = winresource::WindowsResource::new();
    res.set("ProductName", "deepmodebot")
        .set("FileDescription", "deepmodebot CLI")
        .set("CompanyName", "Timothy Vang and deep-mode contributors")
        .set("LegalCopyright", "Copyright (c) 2026 Timothy Vang and deep-mode contributors. MIT License.")
        .set("InternalName", "dmb")
        .set("OriginalFilename", "dmb.exe");
    res.compile().expect("embed Windows version resource");
}
