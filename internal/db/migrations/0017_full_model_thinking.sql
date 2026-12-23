-- T31: 1 = a reasoning full model may think before it answers, 0 = answer at once (contract default false).
ALTER TABLE settings ADD COLUMN full_model_thinking INTEGER NOT NULL DEFAULT 0 CHECK (full_model_thinking IN (0, 1));
