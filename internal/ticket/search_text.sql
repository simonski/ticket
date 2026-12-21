ALTER TABLE issues ADD COLUMN description_text TEXT;
CREATE INDEX issue_project_status_rank ON issues(project,status,rank,id);

UPDATE issues SET description_text = (
 SELECT group_concat(value,' ') FROM json_tree(issues.description) WHERE key='text' AND type='text'
);

CREATE TRIGGER issue_description_insert AFTER INSERT ON issues BEGIN
 UPDATE issues SET description_text = (
  SELECT group_concat(value,' ') FROM json_tree(NEW.description) WHERE key='text' AND type='text'
 ) WHERE id=NEW.id;
END;

CREATE TRIGGER issue_description_update AFTER UPDATE OF description ON issues
WHEN OLD.description <> NEW.description BEGIN
 UPDATE issues SET description_text = (
  SELECT group_concat(value,' ') FROM json_tree(NEW.description) WHERE key='text' AND type='text'
 ) WHERE id=NEW.id;
END;
