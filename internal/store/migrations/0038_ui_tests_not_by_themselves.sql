-- UI tests no longer run by themselves on pull request pushes: that ran on the
-- Pocket AI subscription of whoever switched it on, for the whole team.
UPDATE team_ui_tests SET auto = 0, auto_by = NULL;
UPDATE ui_test_queue SET state = 'dropped', note = 'UI tests no longer run by themselves' WHERE state = 'queued';
