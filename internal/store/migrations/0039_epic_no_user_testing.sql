-- An epic may go without user testing (ATH-975, e.g. "Clean up CI pipeline"):
-- no handover call, no user testers' days; Launch follows AI testing, and
-- its issues don't wait for a user test on the Releases page.
ALTER TABLE epic_plans ADD COLUMN no_user_testing INTEGER NOT NULL DEFAULT 0;
