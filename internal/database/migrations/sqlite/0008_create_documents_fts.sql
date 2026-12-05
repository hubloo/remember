-- The full-text index of the documents: an FTS5 table with external content, which keeps the
-- tokens of the text of each document and reads the text itself from documents. The triggers below
-- keep it in step with documents in the transaction that writes them, so that it is never behind
-- its rows. porter matches the English forms of a word (download, downloads, downloading), which
-- every record is written in; remove_diacritics 2 matches a word with or without its accents.
CREATE VIRTUAL TABLE documents_fts USING fts5 (
  text,
  content = 'documents',
  content_rowid = 'id',
  tokenize = 'porter unicode61 remove_diacritics 2'
);

-- A deletion takes the tokens of the document out of the index for real, rather than marking them
-- deleted until a merge: what a person forgets leaves nothing in the index.
INSERT INTO documents_fts (documents_fts, rank) VALUES ('secure-delete', 1);

CREATE TRIGGER documents_fts_after_insert AFTER INSERT ON documents BEGIN
  INSERT INTO documents_fts (rowid, text) VALUES (new.id, new.text);
END;

-- Removing a person deletes their documents through the cascade, which runs this trigger as well.
CREATE TRIGGER documents_fts_after_delete AFTER DELETE ON documents BEGIN
  INSERT INTO documents_fts (documents_fts, rowid, text) VALUES ('delete', old.id, old.text);
END;

-- A document written again with the same text keeps its tokens.
CREATE TRIGGER documents_fts_after_update AFTER UPDATE OF text ON documents
WHEN old.text IS NOT new.text BEGIN
  INSERT INTO documents_fts (documents_fts, rowid, text) VALUES ('delete', old.id, old.text);
  INSERT INTO documents_fts (rowid, text) VALUES (new.id, new.text);
END;
