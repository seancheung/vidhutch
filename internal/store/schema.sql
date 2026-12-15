PRAGMA foreign_keys = ON;
PRAGMA journal_mode = WAL;
BEGIN IMMEDIATE;

CREATE TABLE media_libraries (
    id          INTEGER PRIMARY KEY AUTOINCREMENT,
    name        TEXT NOT NULL CHECK (length(trim(name)) > 0),
    cover_path  TEXT,
    cover_size_bytes INTEGER CHECK (cover_size_bytes > 0),
    sort_order  INTEGER NOT NULL DEFAULT 0,
    ignore_patterns TEXT NOT NULL DEFAULT '[]'
        CHECK (json_valid(ignore_patterns) AND json_type(ignore_patterns) = 'array'),
    title_rules TEXT NOT NULL DEFAULT '[]'
        CHECK (json_valid(title_rules) AND json_type(title_rules) = 'array'),
    tag_extraction TEXT NOT NULL
        DEFAULT '{"enabled":false,"pattern":"","exclude_pattern":"","remove_from_title":true}'
        CHECK (json_valid(tag_extraction) AND json_type(tag_extraction) = 'object'),
    thumbnail_mode TEXT NOT NULL DEFAULT 'manual' CHECK (thumbnail_mode IN ('manual','auto','disabled')),
    thumbnail_settings TEXT NOT NULL
        DEFAULT '{"rows":3,"cols":3,"max_edge":1080,"start_offset":1,"end_offset":1,"format":"jpeg","jpeg_quality":80,"filter_black_frames":true,"deduplicate_similar":false}'
        CHECK (json_valid(thumbnail_settings) AND json_type(thumbnail_settings) = 'object'),
    created_at  INTEGER NOT NULL,
    updated_at  INTEGER NOT NULL
) STRICT;

CREATE TABLE media_roots (
    id                       INTEGER PRIMARY KEY AUTOINCREMENT,
    library_id               INTEGER NOT NULL REFERENCES media_libraries(id) ON DELETE CASCADE,
    name                     TEXT NOT NULL CHECK (length(trim(name)) > 0),
    path                     TEXT NOT NULL UNIQUE CHECK (length(path) > 0),
    external_playback_prefix TEXT DEFAULT NULL,
    enabled                  INTEGER NOT NULL DEFAULT 1 CHECK (enabled IN (0, 1)),
    include_subfolders       INTEGER NOT NULL DEFAULT 1 CHECK (include_subfolders IN (0, 1)),
    last_scanned_at          INTEGER,
    CHECK (external_playback_prefix IS NULL OR (
        ((substr(external_playback_prefix, 1, 6) IN ('smb://','ftp://')
          AND length(external_playback_prefix) > 6
          AND substr(external_playback_prefix, 7, 1) <> '/')
          OR external_playback_prefix GLOB 'file:///[A-Z]:/*')
        AND external_playback_prefix NOT GLOB '*[@?# ]*'
        AND instr(external_playback_prefix, char(92)) = 0
    ))
) STRICT;

CREATE INDEX ix_roots_library ON media_roots(library_id, id);

CREATE TABLE scan_runs (
    id              INTEGER PRIMARY KEY AUTOINCREMENT,
    media_root_id   INTEGER NOT NULL REFERENCES media_roots(id) ON DELETE CASCADE,
    include_subfolders INTEGER NOT NULL CHECK (include_subfolders IN (0, 1)),
    ignore_patterns TEXT NOT NULL
        CHECK (json_valid(ignore_patterns) AND json_type(ignore_patterns) = 'array'),
    title_rules     TEXT NOT NULL DEFAULT '[]'
        CHECK (json_valid(title_rules) AND json_type(title_rules) = 'array'),
    tag_extraction  TEXT NOT NULL
        DEFAULT '{"enabled":false,"pattern":"","exclude_pattern":"","remove_from_title":true}'
        CHECK (json_valid(tag_extraction) AND json_type(tag_extraction) = 'object'),
    thumbnail_settings TEXT
        CHECK (thumbnail_settings IS NULL OR (json_valid(thumbnail_settings) AND json_type(thumbnail_settings) = 'object')),
    status          TEXT NOT NULL DEFAULT 'queued'
                    CHECK (status IN ('queued','running','awaiting_confirmation',
                                      'completed','failed','cancelled')),
    total_files     INTEGER NOT NULL DEFAULT 0 CHECK (total_files >= 0),
    new_files       INTEGER NOT NULL DEFAULT 0 CHECK (new_files >= 0),
    modified_files  INTEGER NOT NULL DEFAULT 0 CHECK (modified_files >= 0),
    missing_files   INTEGER NOT NULL DEFAULT 0 CHECK (missing_files >= 0),
    failed_files    INTEGER NOT NULL DEFAULT 0 CHECK (failed_files >= 0),
    started_at      INTEGER,
    finished_at     INTEGER,
    UNIQUE (media_root_id, id),
    CHECK (finished_at IS NULL OR started_at IS NULL OR finished_at >= started_at),
    CHECK ((status IN ('completed','failed','cancelled')) = (finished_at IS NOT NULL))
) STRICT;


CREATE UNIQUE INDEX ux_scan_runs_active_root ON scan_runs(media_root_id)
    WHERE status IN ('queued','running','awaiting_confirmation');

CREATE TABLE media_files (
    id                INTEGER PRIMARY KEY AUTOINCREMENT,
    media_root_id     INTEGER NOT NULL REFERENCES media_roots(id) ON DELETE CASCADE,
    relative_path     TEXT NOT NULL CHECK (length(relative_path) > 0
                                      AND relative_path NOT GLOB '/*'
                                      AND instr('/' || relative_path || '/', '/../') = 0),
    filename          TEXT NOT NULL CHECK (length(filename) > 0 AND instr(filename, '/') = 0),
    extension         TEXT NOT NULL DEFAULT '',
    size_bytes        INTEGER NOT NULL CHECK (size_bytes >= 0),
    created_at        INTEGER,
    modified_at       INTEGER NOT NULL,
    source_version    TEXT NOT NULL DEFAULT (lower(hex(randomblob(16))))
                      CHECK (length(source_version) > 0),
    duration_ms       INTEGER CHECK (duration_ms > 0),
    width             INTEGER CHECK (width > 0),
    height            INTEGER CHECK (height > 0),
    container_format  TEXT,
    bitrate           INTEGER CHECK (bitrate > 0),
    status            TEXT NOT NULL DEFAULT 'pending'
                      CHECK (status IN ('pending','ready','missing','failed')),
    probed_at         INTEGER,
    last_seen_scan_id INTEGER,
    UNIQUE (media_root_id, relative_path),
    FOREIGN KEY (media_root_id, last_seen_scan_id)
        REFERENCES scan_runs(media_root_id, id),
    CHECK ((width IS NULL) = (height IS NULL))
) STRICT;

CREATE INDEX ix_files_seen ON media_files(media_root_id, last_seen_scan_id);
CREATE INDEX ix_files_root_id ON media_files(media_root_id, id);
CREATE INDEX ix_files_size ON media_files(size_bytes, id);
CREATE INDEX ix_files_created ON media_files(created_at, id);
CREATE INDEX ix_files_modified ON media_files(modified_at, id);
CREATE INDEX ix_files_duration ON media_files(duration_ms, id);
CREATE INDEX ix_files_pixels ON media_files(width * height, id);

CREATE TABLE media_streams (
    id             INTEGER PRIMARY KEY AUTOINCREMENT,
    media_file_id  INTEGER NOT NULL REFERENCES media_files(id) ON DELETE CASCADE,
    stream_index   INTEGER NOT NULL CHECK (stream_index >= 0),
    type           TEXT NOT NULL CHECK (type IN ('video','audio','subtitle')),
    codec          TEXT NOT NULL CHECK (length(trim(codec)) > 0),
    profile        TEXT,
    level          INTEGER,
    pixel_format   TEXT,
    bit_depth      INTEGER CHECK (bit_depth > 0),
    width          INTEGER CHECK (width > 0),
    height         INTEGER CHECK (height > 0),
    rotation       INTEGER,
    frame_rate     TEXT,
    channels       INTEGER CHECK (channels > 0),
    sample_rate    INTEGER CHECK (sample_rate > 0),
    language       TEXT,
    is_default     INTEGER NOT NULL DEFAULT 0 CHECK (is_default IN (0, 1)),
    UNIQUE (media_file_id, stream_index)
) STRICT;

CREATE TABLE videos (
    id              INTEGER PRIMARY KEY AUTOINCREMENT,
    media_file_id   INTEGER NOT NULL UNIQUE REFERENCES media_files(id) ON DELETE CASCADE,
    title           TEXT NOT NULL CHECK (length(trim(title)) > 0),
    title_edited    INTEGER NOT NULL DEFAULT 0 CHECK (title_edited IN (0, 1)),
    is_favorite     INTEGER NOT NULL DEFAULT 0 CHECK (is_favorite IN (0, 1)),
    created_at      INTEGER NOT NULL,
    updated_at      INTEGER NOT NULL,
    CHECK (updated_at >= created_at)
) STRICT;

CREATE INDEX ix_videos_title ON videos(title COLLATE NOCASE, id);
CREATE INDEX ix_videos_added ON videos(created_at, id);
CREATE INDEX ix_videos_favorite ON videos(title COLLATE NOCASE, id)
    WHERE is_favorite = 1;

CREATE TABLE tags (
    id          INTEGER PRIMARY KEY AUTOINCREMENT,
    name        TEXT NOT NULL COLLATE NOCASE UNIQUE
                CHECK (name = trim(name) AND length(name) > 0),
    color       TEXT,
    created_at  INTEGER NOT NULL,
    CHECK (color IS NULL OR (length(color) = 7 AND substr(color, 1, 1) = '#'
                             AND substr(color, 2) NOT GLOB '*[^0-9A-Fa-f]*'))
) STRICT;

CREATE TABLE video_tags (
    video_id INTEGER NOT NULL REFERENCES videos(id) ON DELETE CASCADE,
    tag_id   INTEGER NOT NULL REFERENCES tags(id) ON DELETE CASCADE,
    PRIMARY KEY (video_id, tag_id)
) STRICT, WITHOUT ROWID;

CREATE INDEX ix_video_tags_reverse ON video_tags(tag_id, video_id);

-- Preserve shared tags and tags temporarily unlinked while editing a video.
CREATE TRIGGER prune_deleted_video_tags AFTER DELETE ON video_tags
WHEN NOT EXISTS (SELECT 1 FROM videos WHERE id = OLD.video_id)
BEGIN
    DELETE FROM tags WHERE id = OLD.tag_id
        AND NOT EXISTS (SELECT 1 FROM video_tags WHERE tag_id = OLD.tag_id);
END;

CREATE TABLE markers (
    id           INTEGER PRIMARY KEY AUTOINCREMENT,
    video_id     INTEGER NOT NULL REFERENCES videos(id) ON DELETE CASCADE,
    name         TEXT NOT NULL CHECK (length(trim(name)) > 0),
    position_ms  INTEGER NOT NULL CHECK (position_ms >= 0),
    created_at   INTEGER NOT NULL,
    updated_at   INTEGER NOT NULL,
    CHECK (updated_at >= created_at)
) STRICT;

CREATE INDEX ix_markers_timeline ON markers(video_id, position_ms, id);

CREATE TABLE marker_thumbnails (
    marker_id    INTEGER PRIMARY KEY REFERENCES markers(id) ON DELETE CASCADE,
    size_bytes   INTEGER CHECK (size_bytes > 0),
    path         TEXT NOT NULL UNIQUE CHECK (length(path) > 0 AND path NOT GLOB '*/*' AND path NOT GLOB '*\*'),
    generated_at INTEGER NOT NULL
) STRICT;

CREATE TABLE thumbnails (
    id              INTEGER PRIMARY KEY AUTOINCREMENT,
    video_id        INTEGER NOT NULL UNIQUE REFERENCES videos(id) ON DELETE CASCADE,
    path            TEXT NOT NULL UNIQUE CHECK (length(path) > 0 AND path NOT GLOB '*/*' AND path NOT GLOB '*\*'),
    width           INTEGER NOT NULL CHECK (width > 0),
    height          INTEGER NOT NULL CHECK (height > 0),
    size_bytes      INTEGER NOT NULL CHECK (size_bytes > 0),
    source_version  TEXT NOT NULL CHECK (length(source_version) > 0),
    generated_at    INTEGER NOT NULL
) STRICT;

CREATE TABLE jobs (
    id              INTEGER PRIMARY KEY AUTOINCREMENT,
    type            TEXT NOT NULL CHECK (type IN ('scan','probe','thumbnail','marker_thumbnail','extract_titles','extract_tags')),
    status          TEXT NOT NULL DEFAULT 'queued'
                    CHECK (status IN ('queued','running','completed','failed','cancelled')),
    priority        INTEGER NOT NULL DEFAULT 0,
    library_id      INTEGER REFERENCES media_libraries(id) ON DELETE CASCADE,
    scan_run_id     INTEGER REFERENCES scan_runs(id) ON DELETE CASCADE,
    media_file_id   INTEGER REFERENCES media_files(id) ON DELETE CASCADE,
    source_version  TEXT,
    payload         TEXT NOT NULL DEFAULT '{}'
                    CHECK (json_valid(payload) AND json_type(payload) = 'object'),
    progress        INTEGER CHECK (progress BETWEEN 0 AND 100),
    total_files     INTEGER NOT NULL DEFAULT 0 CHECK (total_files >= 0),
    processed_files INTEGER NOT NULL DEFAULT 0 CHECK (processed_files BETWEEN 0 AND total_files),
    updated_files   INTEGER NOT NULL DEFAULT 0 CHECK (updated_files BETWEEN 0 AND processed_files),
    attempts        INTEGER NOT NULL DEFAULT 0 CHECK (attempts >= 0),
    max_attempts    INTEGER NOT NULL DEFAULT 3 CHECK (max_attempts >= 1),
    error_message   TEXT,
    created_at      INTEGER NOT NULL,
    started_at      INTEGER,
    finished_at     INTEGER,
    CHECK (attempts <= max_attempts),
    CHECK (finished_at IS NULL OR finished_at >= created_at),
    CHECK (started_at IS NULL OR started_at >= created_at),
    CHECK (finished_at IS NULL OR started_at IS NULL OR finished_at >= started_at),
    CHECK ((status IN ('completed','failed','cancelled')) = (finished_at IS NOT NULL)),
    CHECK (status <> 'running' OR (started_at IS NOT NULL AND attempts > 0)),
    CHECK ((type IN ('extract_titles','extract_tags') AND library_id IS NOT NULL
                         AND scan_run_id IS NULL AND media_file_id IS NULL AND source_version IS NULL)
        OR (type = 'scan' AND library_id IS NULL AND scan_run_id IS NOT NULL AND media_file_id IS NULL
                         AND source_version IS NULL)
        OR (type IN ('probe','thumbnail','marker_thumbnail') AND library_id IS NULL AND media_file_id IS NOT NULL
                         AND source_version IS NOT NULL AND length(source_version) > 0)),
    CHECK (type <> 'marker_thumbnail' OR status = 'completed' OR json_type(payload, '$.marker_id') IS 'integer')
) STRICT;

CREATE UNIQUE INDEX ux_jobs_scan ON jobs(scan_run_id) WHERE type = 'scan';
CREATE UNIQUE INDEX ux_jobs_active_file ON jobs(type, media_file_id, source_version)
    WHERE type IN ('probe','thumbnail') AND status IN ('queued','running');
CREATE UNIQUE INDEX ux_jobs_active_marker ON jobs(json_extract(payload, '$.marker_id'))
    WHERE type = 'marker_thumbnail' AND status IN ('queued','running');
CREATE INDEX ix_jobs_dispatch ON jobs(priority DESC, created_at, id) WHERE status = 'queued';
CREATE INDEX ix_jobs_status_type ON jobs(status, type, created_at DESC, id DESC);
CREATE INDEX ix_jobs_run ON jobs(scan_run_id, status);
CREATE INDEX ix_jobs_file ON jobs(media_file_id, created_at DESC);
CREATE INDEX ix_jobs_library ON jobs(library_id, type, status) WHERE library_id IS NOT NULL;

CREATE TABLE settings (
    key   TEXT PRIMARY KEY,
    value TEXT NOT NULL CHECK (json_valid(value)),
    CHECK (CASE
        WHEN key IN ('queue.concurrency','transcode.max_concurrent','hls.segment_duration')
            THEN json_type(value) = 'integer' AND json_extract(value, '$') > 0
        WHEN key IN ('queue.paused','transcode.cpu_fallback','player.show_timeline_markers',
                     'player.default_muted','player.generate_marker_thumbnails')
            THEN json_type(value) IN ('true','false')
        WHEN key = 'transcode.acceleration'
            THEN value IN ('"auto"','"vaapi"','"qsv"','"nvenc"','"cpu"')
        WHEN key = 'transcode.max_resolution'
            THEN value IN ('0','480','720','1080','1440','2160')
        ELSE 0 END)
) STRICT, WITHOUT ROWID;

INSERT INTO settings(key, value) VALUES
    ('queue.concurrency',                 '1'),
    ('queue.paused',                      'false'),
    ('player.show_timeline_markers',      'true'),
    ('player.default_muted',              'false'),
    ('player.generate_marker_thumbnails', 'false'),
    ('transcode.acceleration',            '"auto"'),
    ('transcode.max_concurrent',          '1'),
    ('transcode.max_resolution',          '0'),
    ('transcode.cpu_fallback',            'true'),
    ('hls.segment_duration',              '6');

CREATE TABLE smart_collections (
    id       INTEGER PRIMARY KEY AUTOINCREMENT,
    name     TEXT NOT NULL COLLATE NOCASE UNIQUE CHECK (length(trim(name)) > 0),
    query    TEXT NOT NULL,
    revision INTEGER NOT NULL DEFAULT 1
) STRICT;

PRAGMA user_version=19;
COMMIT;

