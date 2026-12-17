-- T13: plain-text reply of the fast model: 1 = speak it, 0 = hand to the full model (contract default false).
ALTER TABLE settings ADD COLUMN fast_model_answers INTEGER NOT NULL DEFAULT 0 CHECK (fast_model_answers IN (0, 1));
