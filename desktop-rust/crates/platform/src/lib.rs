//! OS-facing helpers with no product rules: profile paths, window defaults and log redaction.

use std::path::{Path, PathBuf};

/// Resolve the profile directory from an explicit override or OS conventions.
/// Session-only mode uses a caller-provided temp directory and never touches user data.
pub fn profile_dir(override_dir: Option<&Path>, session_temp: Option<&Path>) -> PathBuf {
    if let Some(dir) = override_dir {
        return dir.to_path_buf();
    }
    if let Some(dir) = session_temp {
        return dir.to_path_buf();
    }
    if let Ok(xdg) = std::env::var("XDG_CONFIG_HOME") {
        if !xdg.trim().is_empty() {
            return PathBuf::from(xdg).join("nixio-rust");
        }
    }
    #[cfg(target_os = "windows")]
    {
        if let Ok(appdata) = std::env::var("APPDATA") {
            if !appdata.trim().is_empty() {
                return PathBuf::from(appdata).join("Nixio");
            }
        }
    }
    #[cfg(target_os = "macos")]
    {
        if let Ok(home) = std::env::var("HOME") {
            return PathBuf::from(home)
                .join("Library")
                .join("Application Support")
                .join("Nixio");
        }
    }
    if let Ok(home) = std::env::var("HOME") {
        return PathBuf::from(home).join(".config").join("nixio-rust");
    }
    std::env::temp_dir().join("nixio-rust-profile")
}

/// Default window geometry keeps the canvas usable at 1366x768 and scales with DPI.
#[derive(Debug, Clone, Copy, PartialEq)]
pub struct WindowConfig {
    pub width: f32,
    pub height: f32,
    pub min_width: f32,
    pub min_height: f32,
    pub dpi_scale: f32,
}

impl Default for WindowConfig {
    fn default() -> Self {
        Self {
            width: 1366.0,
            height: 768.0,
            min_width: 960.0,
            min_height: 600.0,
            dpi_scale: 1.0,
        }
    }
}

impl WindowConfig {
    pub fn with_dpi(mut self, scale: f32) -> Self {
        self.dpi_scale = if scale.is_finite() { scale.clamp(0.75, 3.0) } else { 1.0 };
        self
    }
}

/// Redact secret-shaped tokens from a log line. The core never logs keys; this is a
/// second guard for launcher diagnostics.
pub fn redact_log_line(line: &str) -> String {
    let mut out = String::with_capacity(line.len());
    let mut redact_next = false;
    for token in line.split_whitespace() {
        if !out.is_empty() {
            out.push(' ');
        }
        let lower = token.to_ascii_lowercase();
        if redact_next {
            out.push_str("[redacted]");
            // "authorization: Bearer <token>" has two header words before the value.
            redact_next = lower == "bearer" || lower == "authorization:" || lower == "token" || lower == "key";
            continue;
        }
        let bare_header = lower == "bearer" || lower == "authorization:" || lower == "token" || lower == "key";
        let flagged = bare_header
            || lower.contains("sk-")
            || lower.contains("bearer")
            || lower.contains("api_key=")
            || lower.contains("apikey=")
            || lower.contains("key=")
            || lower.contains("authorization:")
            || lower.contains("token=");
        if flagged {
            out.push_str("[redacted]");
            redact_next = bare_header || lower.ends_with("key=") || lower.ends_with("token=");
        } else {
            out.push_str(token);
        }
    }
    out
}

/// Reject any core binary that is not an absolute file inside the expected bundle root.
pub fn verify_bundled_binary(bundle_root: &Path, candidate: &Path) -> Result<PathBuf, &'static str> {
    if !bundle_root.is_absolute() || !candidate.is_absolute() {
        return Err("bundle and binary paths must be absolute");
    }
    if !candidate.starts_with(bundle_root) {
        return Err("core binary is outside the verified bundle");
    }
    if candidate
        .components()
        .any(|c| matches!(c, std::path::Component::ParentDir | std::path::Component::CurDir))
    {
        return Err("core binary path contains relative segments");
    }
    let meta = std::fs::metadata(candidate).map_err(|_| "core binary is missing")?;
    if !meta.is_file() {
        return Err("core binary is not a regular file");
    }
    Ok(candidate.to_path_buf())
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn profile_override_wins_and_session_is_separate() {
        let custom = PathBuf::from("/tmp/custom-profile");
        assert_eq!(profile_dir(Some(&custom), None), custom);
        let session = PathBuf::from("/tmp/session-profile");
        assert_eq!(profile_dir(None, Some(&session)), session);
    }

    #[test]
    fn window_config_clamps_dpi_and_keeps_default_size() {
        let cfg = WindowConfig::default().with_dpi(1.5);
        assert_eq!(cfg.width, 1366.0);
        assert_eq!(cfg.dpi_scale, 1.5);
        assert_eq!(WindowConfig::default().with_dpi(f32::NAN).dpi_scale, 1.0);
        assert_eq!(WindowConfig::default().with_dpi(100.0).dpi_scale, 3.0);
    }

    #[test]
    fn log_redaction_hides_secret_shapes() {
        let line = "request failed key=sk-abcdef123456 authorization: Bearer abc.def ok";
        let red = redact_log_line(line);
        assert!(!red.contains("sk-abcdef"));
        assert!(!red.contains("abc.def"));
        assert!(red.contains("[redacted]"));
        assert!(red.contains(" ok"));
    }

    #[test]
    fn bundled_binary_requires_absolute_path_inside_bundle() {
        assert!(verify_bundled_binary(Path::new("bundle"), Path::new("/tmp/core")).is_err());
        assert!(verify_bundled_binary(Path::new("/bundle"), Path::new("/other/core")).is_err());
        assert!(verify_bundled_binary(Path::new("/bundle"), Path::new("/bundle/../core")).is_err());
    }
}
