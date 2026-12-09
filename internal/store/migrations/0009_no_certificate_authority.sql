-- The Hub has no certificate authority of its own (ADR 0012): every
-- browser reaches it through the Tunnel, and inside the Core everything is
-- plain HTTP. Hubs installed with one are reinstalled; nothing migrates.
DROP TABLE IF EXISTS certificate_authority;
