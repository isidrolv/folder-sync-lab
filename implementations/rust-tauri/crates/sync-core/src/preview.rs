//! Read-only folder comparison; no profiles or publication are performed.
use crate::{
    paths::validate_pair,
    planner::plan,
    scanner::scan,
    volume::{volume_info, VolumeInfo},
    RunControl, SyncError, SyncMode, SyncPlan,
};
use serde::Serialize;
use std::path::Path;

#[derive(Serialize)]
pub struct Preview {
    pub plan: SyncPlan,
    pub left_volume: VolumeInfo,
    pub right_volume: VolumeInfo,
}

pub fn analyze_folders(
    left: &Path,
    right: &Path,
    control: &RunControl,
) -> Result<Preview, SyncError> {
    control.checkpoint()?;
    let roots = validate_pair(left, right)?;
    let left_volume = volume_info(&roots.left)?;
    let right_volume = volume_info(&roots.right)?;
    let left = scan(&roots.left, control)?;
    let right = scan(&roots.right, control)?;
    let plan = plan(&left, &right, None, SyncMode::OneWay);
    Ok(Preview {
        plan,
        left_volume,
        right_volume,
    })
}
