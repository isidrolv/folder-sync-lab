//! Immutable, read-only preview. This is not an authorization to write files.
use crate::{
    paths::{validate_pair, ValidatedPair},
    planner::plan,
    scanner::scan,
    store::{Profile, Store},
    RunControl, Snapshot, SyncError, SyncPlan,
};

pub struct PreparedSync {
    profile: Profile,
    pair: ValidatedPair,
    left: Snapshot,
    right: Snapshot,
    plan: SyncPlan,
}
impl PreparedSync {
    pub fn prepare(
        store: &Store,
        profile_id: &str,
        control: &RunControl,
    ) -> Result<Self, SyncError> {
        control.checkpoint()?;
        if !store.pending_intents(profile_id)?.is_empty() {
            return Err(SyncError::Changed(
                "Profile requires recovery before analysis".into(),
            ));
        }
        let profile = store
            .load_profile(profile_id)?
            .ok_or_else(|| SyncError::Changed("Profile does not exist".into()))?;
        let pair = validate_pair(&profile.left_path, &profile.right_path)?;
        pair.left.verify_identity(&profile.left_volume)?;
        pair.right.verify_identity(&profile.right_volume)?;
        let left = scan(&pair.left, control)?;
        let right = scan(&pair.right, control)?;
        let plan = plan(&left, &right, None, profile.mode);
        if !plan.issues.is_empty() {
            return Err(SyncError::Changed(format!(
                "Analysis contains {} issue(s); no execution preview created",
                plan.issues.len()
            )));
        }
        Ok(Self {
            profile,
            pair,
            left,
            right,
            plan,
        })
    }
    pub fn plan(&self) -> &SyncPlan {
        &self.plan
    }
    /// Compare both trees and profile immediately before a future execution.
    /// Writers MUST additionally lock and recheck each item during publication.
    pub fn revalidate(&self, store: &Store, control: &RunControl) -> Result<(), SyncError> {
        control.checkpoint()?;
        if !store.pending_intents(&self.profile.id)?.is_empty() {
            return Err(SyncError::Changed(
                "Profile requires recovery before revalidation".into(),
            ));
        }
        if store.load_profile(&self.profile.id)?.as_ref() != Some(&self.profile) {
            return Err(SyncError::Changed("Profile changed after preview".into()));
        }
        self.pair.left.verify_identity(&self.profile.left_volume)?;
        self.pair
            .right
            .verify_identity(&self.profile.right_volume)?;
        let left = scan(&self.pair.left, control)?;
        let right = scan(&self.pair.right, control)?;
        if left != self.left
            || right != self.right
            || !left.issues.is_empty()
            || !right.issues.is_empty()
        {
            return Err(SyncError::Changed(
                "Folders changed after preview; analyze again".into(),
            ));
        }
        Ok(())
    }
}
