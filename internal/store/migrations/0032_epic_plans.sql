-- Epic plans (the Roadmap): an epic's start date, target launch date and
-- "Done when", and the sign-offs that move it through the testing flow agreed
-- for every feature: Build → AI testing → Handover (call) → User testing (the
-- team's user testers, 7 days by default) → Launched. Target handover =
-- launch − the testing days; it is worked out, never stored.
CREATE TABLE epic_plans (
  issue_id        INTEGER PRIMARY KEY REFERENCES issues(id) ON DELETE CASCADE,
  start_date      TEXT NOT NULL DEFAULT '',
  launch_date     TEXT NOT NULL DEFAULT '',
  done_when       TEXT NOT NULL DEFAULT '',
  built_at        TEXT,
  built_by        INTEGER REFERENCES users(id) ON DELETE SET NULL,
  ai_tested_at    TEXT,
  ai_tested_by    INTEGER REFERENCES users(id) ON DELETE SET NULL,
  handed_over_at  TEXT,
  handed_over_by  INTEGER REFERENCES users(id) ON DELETE SET NULL,
  user_tested_at  TEXT,
  user_tested_by  INTEGER REFERENCES users(id) ON DELETE SET NULL,
  launched_at     TEXT,
  launched_by     INTEGER REFERENCES users(id) ON DELETE SET NULL,
  test_reminded_at TEXT,
  updated_at      TEXT NOT NULL DEFAULT ''
);
