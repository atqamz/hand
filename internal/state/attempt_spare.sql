ALTER TABLE attempt ADD COLUMN spare INTEGER NOT NULL DEFAULT 0;

UPDATE attempt SET spare = 1 WHERE account != '' AND EXISTS (
    SELECT 1 FROM event e WHERE e.kind = 'fleet.spare_set' AND e.detail LIKE attempt.harness || ' % ' || attempt.account
);
