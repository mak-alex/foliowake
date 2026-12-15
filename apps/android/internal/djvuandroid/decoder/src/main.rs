use djvu_rs::{
    Document,
    resource_limits::{ParseOptions, ResourceLimits},
};
use std::{
    env,
    error::Error,
    io::{self, BufWriter, Read, Write},
};

const DIRECTORY_LIMIT: u64 = 4 << 20;
const INPUT_LIMIT: u64 = 128 << 20;
const LIMITS: ResourceLimits = ResourceLimits {
    max_file_bytes: Some(INPUT_LIMIT),
    max_pages: Some(10_000),
    max_components: Some(20_000),
    max_page_pixels: Some(48 << 20),
    max_total_pixels: None,
    max_decoded_bytes: Some(256 << 20),
    max_render_pixels: Some(2048 * 2048),
};

enum Command {
    Render { page: usize, edge: u32 },
    Text,
    Directory,
}

fn command(args: &[String]) -> Option<Command> {
    match args {
        [directory, input] if directory == "--decode-directory" && input == "-" => {
            Some(Command::Directory)
        }
        [detail, input] if detail == "--detail=page" && input == "-" => Some(Command::Text),
        [format, page, size, input, output]
            if format == "-format=ppm" && input == "-" && output == "-" =>
        {
            let page = page.strip_prefix("-page=")?.parse::<usize>().ok()?;
            let (width, height) = size.strip_prefix("-size=")?.split_once('x')?;
            let edge = width.parse().ok()?;
            (width == height && (1..=2048).contains(&edge) && page > 0).then(|| Command::Render {
                page: page - 1,
                edge,
            })
        }
        _ => None,
    }
}

fn render(
    document: &Document,
    page: usize,
    edge: u32,
    out: &mut impl Write,
) -> Result<(), Box<dyn Error>> {
    let page = document.page(page)?;
    let width = page.display_width();
    let height = page.display_height();
    let side = width.max(height);
    if width == 0 || height == 0 || side > 8192 {
        return Err("invalid page dimensions".into());
    }
    let scaled = |value: u32| (value * edge / side).max(1);
    let pixmap = page.render_to_size(scaled(width), scaled(height))?;
    write!(out, "P6\n{} {}\n255\n", pixmap.width, pixmap.height)?;
    for rgba in pixmap.data.chunks_exact(4) {
        out.write_all(&rgba[..3])?;
    }
    Ok(())
}

fn extract_text(document: &Document, out: &mut impl Write) -> Result<(), Box<dyn Error>> {
    for page in 0..document.page_count() {
        let Some(text) = document.page(page)?.text()? else {
            writeln!(out, "()")?;
            continue;
        };
        // Совместимо с постраничным выводом djvutxt. Координаты читалка не использует.
        write!(out, "(page 0 0 0 0 \"")?;
        for character in text.chars() {
            match character {
                '\\' => write!(out, "\\\\")?,
                '"' => write!(out, "\\\"")?,
                '\n' => write!(out, "\\n")?,
                '\r' => write!(out, "\\r")?,
                '\t' => write!(out, "\\t")?,
                control if control.is_control() => write!(out, "\\u{:04x}", control as u32)?,
                plain => write!(out, "{plain}")?,
            }
        }
        writeln!(out, "\")")?;
    }
    Ok(())
}

fn main() -> Result<(), Box<dyn Error>> {
    let args: Vec<_> = env::args().skip(1).collect();
    let command = command(&args).ok_or("unsupported decoder arguments")?;
    let directory = matches!(command, Command::Directory);
    let limit = if directory {
        DIRECTORY_LIMIT
    } else {
        INPUT_LIMIT
    };
    let mut data = Vec::new();
    io::stdin().lock().take(limit + 1).read_to_end(&mut data)?;
    if data.len() as u64 > limit {
        return Err("input limit exceeded".into());
    }
    if directory {
        // The pinned BZZ API decodes eagerly with 4 MiB blocks and a 256 MiB total output limit.
        // Go runs one Android decoder at a time and cancels each child process after 20 seconds.
        let decoded = djvu_bzz::decode(&data)?;
        if decoded.len() as u64 > DIRECTORY_LIMIT {
            return Err("directory limit exceeded".into());
        }
        io::stdout().lock().write_all(&decoded)?;
        return Ok(());
    }
    let document = Document::from_bytes_with_options(
        data,
        &ParseOptions {
            limits: Some(LIMITS),
        },
    )?;
    let mut out = BufWriter::new(io::stdout().lock());
    match command {
        Command::Render { page, edge } => render(&document, page, edge, &mut out)?,
        Command::Text => extract_text(&document, &mut out)?,
        Command::Directory => unreachable!(),
    }
    out.flush()?;
    Ok(())
}
