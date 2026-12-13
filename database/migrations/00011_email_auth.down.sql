-- Email enrollment and reset history are account security state.
-- A prior application release can be restored while preserving this additive schema.
DO $$ BEGIN
    RAISE EXCEPTION 'Email authentication migration is forward-only';
END $$;
