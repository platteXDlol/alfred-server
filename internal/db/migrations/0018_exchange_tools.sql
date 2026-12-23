-- T32: tools used in the exchange, for the model's history: JSON array of {name, args, result}; NULL = none.
ALTER TABLE exchange ADD COLUMN tools TEXT;
