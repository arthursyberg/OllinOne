-- First-run setup ends with an optional step to paste an SSH key for
-- repairs. The step is open once the first Admin exists and closes for good
-- when it is taken (a key set, or skipped): this row records that. A Hub
-- set up before the step existed never offers it; its Admins use settings.
-- The key itself is not stored here but in the file the Core's sshd reads.
CREATE TABLE ssh_setup_step (
    singleton boolean PRIMARY KEY DEFAULT true CHECK (singleton),
    taken_at  timestamptz NOT NULL DEFAULT now()
);
INSERT INTO ssh_setup_step (singleton)
    SELECT true WHERE EXISTS (SELECT 1 FROM users WHERE role = 'admin');
