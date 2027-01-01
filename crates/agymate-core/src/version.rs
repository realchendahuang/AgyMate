pub const VERSION: &str = env!("CARGO_PKG_VERSION");
pub const COMMIT: &str = match option_env!("AGYMATE_GIT_COMMIT") {
    Some(c) => c,
    None => "dev",
};
pub const BUILD_TIME: &str = match option_env!("AGYMATE_BUILD_TIME") {
    Some(t) => t,
    None => "unknown",
};

pub fn full_version() -> String {
    format!("{VERSION} ({COMMIT}, {BUILD_TIME})")
}

#[derive(Debug, Clone, serde::Serialize, serde::Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct VersionInfo {
    pub version: String,
    pub full_version: String,
    pub commit: String,
    pub build_time: String,
    pub runtime: String,
}

impl Default for VersionInfo {
    fn default() -> Self {
        Self {
            version: VERSION.to_string(),
            full_version: full_version(),
            commit: COMMIT.to_string(),
            build_time: BUILD_TIME.to_string(),
            runtime: "rust+nsh".to_string(),
        }
    }
}
