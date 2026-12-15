use std::{
    io::Write,
    process::{Command, Output, Stdio},
};

const BOOK: &[u8] = include_bytes!("../../../../../../tests/testdata/synthetic-pages.djvu");

fn decode(args: &[&str], input: &[u8]) -> Output {
    let mut child = Command::new(env!("CARGO_BIN_EXE_foliowake-djvu"))
        .args(args)
        .stdin(Stdio::piped())
        .stdout(Stdio::piped())
        .stderr(Stdio::piped())
        .spawn()
        .unwrap();
    child.stdin.take().unwrap().write_all(input).unwrap();
    child.wait_with_output().unwrap()
}

#[test]
fn renders_physical_pages_and_preserves_missing_text() {
    let raster = |page: &str| decode(&["-format=ppm", page, "-size=512x512", "-", "-"], BOOK);
    let cover = raster("-page=1");
    let page = raster("-page=3");
    assert!(cover.status.success() && page.status.success());
    assert!(cover.stdout.starts_with(b"P6\n384 512\n255\n"));
    assert!(page.stdout.starts_with(b"P6\n512 384\n255\n"));

    let text = decode(&["--detail=page", "-"], BOOK);
    assert!(text.status.success());
    assert_eq!(
        String::from_utf8(text.stdout).unwrap(),
        "(page 0 0 0 0 \"Synthetic page number 1\\n\")\n()\n(page 0 0 0 0 \"Synthetic page number 2\\n\")\n"
    );
}

#[test]
fn rejects_bad_input_and_page_numbers() {
    let options = ["-format=ppm", "-page=1", "-size=512x512", "-", "-"];
    let broken = decode(&options, &BOOK[..24]);
    assert!(!broken.status.success() && broken.stdout.is_empty());
    let missing = decode(&["-format=ppm", "-page=4", "-size=512x512", "-", "-"], BOOK);
    assert!(!missing.status.success() && missing.stdout.is_empty());
    let zero = decode(&["-format=ppm", "-page=0", "-size=512x512", "-", "-"], BOOK);
    assert_eq!(zero.status.code(), Some(1));
    assert!(zero.stdout.is_empty());
    assert!(
        String::from_utf8(zero.stderr)
            .unwrap()
            .contains("unsupported decoder arguments")
    );
}
