#[derive(Debug, thiserror::Error)]
pub enum SyncError {
    #[error("I/O: {0}")]
    Io(#[from] std::io::Error),
    #[error("Invalid root: {0}")]
    InvalidRoot(String),
    #[error("Unsupported: {0}")]
    Unsupported(String),
    #[error("Changed since validation: {0}")]
    Changed(String),
    #[error("Operation cancelled")]
    Cancelled,
    #[error("Database: {0}")]
    Database(#[from] rusqlite::Error),
    #[error("Serialization: {0}")]
    Serialization(#[from] serde_json::Error),
}
