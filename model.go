package main

import "time"

type AuditConfig struct {
	MediaRoot     string
	BackupRoot    string
	OutputDir     string
	MusicXML      string
	CloudJSON     string
	Workers       int
	SkipMusic     bool
	SkipMetadata  bool
	KeepSnapshots bool
}

type SafetyBackupConfig struct {
	LibraryPackage    string
	PreviousLibraries string
	OutputDir         string
	MirrorDir         string
	AuditDir          string
	SkipQuitMusic     bool
}

type StageRestoreConfig struct {
	AuditJSON        string
	PersistentID     string
	MediaRoot        string
	OutputDir        string
	StagingPlaylist  string
	ExpectOldRemoved bool
	Execute          bool
}

type StageVerifyConfig struct {
	RunDir string
}

type ReplaceStagedConfig struct {
	RunDir  string
	Execute bool
}

type RecoveryPlanConfig struct {
	AuditJSON string
	OutputDir string
}

type DownloadProbeConfig struct {
	RecoveryPlanJSON string
	OutputDir        string
	Actions          string
	Skip             int
	Limit            int
	Timeout          time.Duration
	Execute          bool
}

type StageRestorePlan struct {
	SchemaVersion       int                  `json:"schema_version"`
	CreatedAt           time.Time            `json:"created_at"`
	ExecuteRequested    bool                 `json:"execute_requested"`
	AuditJSON           string               `json:"audit_json"`
	AuditSHA256         string               `json:"audit_sha256"`
	OldTrack            *MusicTrack          `json:"old_track"`
	OldState            string               `json:"old_state"`
	OldRecommendation   string               `json:"old_recommendation"`
	OldMemberships      []PlaylistMembership `json:"old_memberships,omitempty"`
	ExpectOldRemoved    bool                 `json:"expect_old_removed"`
	SourceKind          string               `json:"source_kind"`
	SourcePath          string               `json:"source_path"`
	SourceRelativePath  string               `json:"source_relative_path"`
	SourceConfidence    string               `json:"source_confidence"`
	SourceScore         int                  `json:"source_score"`
	SourceReasons       string               `json:"source_reasons"`
	SourceSHA256        string               `json:"source_sha256"`
	SourceDecodeChecked bool                 `json:"source_decode_checked"`
	MediaRoot           string               `json:"media_root"`
	DestinationPath     string               `json:"destination_path"`
	CopyRequired        bool                 `json:"copy_required"`
	StagingPlaylist     string               `json:"staging_playlist"`
	SafetyNotes         []string             `json:"safety_notes"`
}

type StageRestoreResult struct {
	SchemaVersion        int       `json:"schema_version"`
	StartedAt            time.Time `json:"started_at"`
	FinishedAt           time.Time `json:"finished_at"`
	Phase                string    `json:"phase"`
	Error                string    `json:"error,omitempty"`
	SourceSHA256         string    `json:"source_sha256"`
	DestinationSHA256    string    `json:"destination_sha256,omitempty"`
	Copied               bool      `json:"copied"`
	OldPersistentID      string    `json:"old_persistent_id"`
	OldTrackStillPresent bool      `json:"old_track_still_present"`
	NewPersistentID      string    `json:"new_persistent_id,omitempty"`
	NewDatabaseID        int64     `json:"new_database_id,omitempty"`
	NewClass             string    `json:"new_class,omitempty"`
	NewCloudStatus       string    `json:"new_cloud_status,omitempty"`
	NewLocation          string    `json:"new_location,omitempty"`
	NewLocationSHA256    string    `json:"new_location_sha256,omitempty"`
	NewDecodeChecked     bool      `json:"new_decode_checked"`
	StagingPlaylist      string    `json:"staging_playlist"`
	StagingPlaylistID    string    `json:"staging_playlist_id,omitempty"`
	StagingMembershipOK  bool      `json:"staging_membership_ok"`
}

type PlaylistReplacementPlan struct {
	Name                 string `json:"name"`
	PersistentID         string `json:"persistent_id"`
	OriginalTrackCount   int    `json:"original_track_count"`
	CurrentTrackCount    int    `json:"current_track_count"`
	OriginalPositions    []int  `json:"original_positions"`
	CurrentOldPositions  []int  `json:"current_old_positions"`
	CurrentNewPositions  []int  `json:"current_new_positions"`
	ReplacementCount     int    `json:"replacement_count"`
	ExpectedFinalCount   int    `json:"expected_final_count"`
	ExactPositionPending bool   `json:"exact_position_pending"`
}

type ReplaceStagedPlan struct {
	SchemaVersion       int                       `json:"schema_version"`
	CreatedAt           time.Time                 `json:"created_at"`
	ExecuteRequested    bool                      `json:"execute_requested"`
	StageRunDir         string                    `json:"stage_run_dir"`
	StagePlanSHA256     string                    `json:"stage_plan_sha256"`
	StageResultSHA256   string                    `json:"stage_result_sha256"`
	OldPersistentID     string                    `json:"old_persistent_id"`
	OldClass            string                    `json:"old_class"`
	OldCloudStatus      string                    `json:"old_cloud_status"`
	NewPersistentID     string                    `json:"new_persistent_id"`
	NewClass            string                    `json:"new_class"`
	NewCloudStatus      string                    `json:"new_cloud_status"`
	NewLocation         string                    `json:"new_location"`
	ExpectedSHA256      string                    `json:"expected_sha256"`
	Playlists           []PlaylistReplacementPlan `json:"playlists"`
	DestructiveAction   string                    `json:"destructive_action"`
	NonDestructiveSteps []string                  `json:"non_destructive_steps"`
}

type PlaylistReplacementResult struct {
	Name                  string `json:"name"`
	PersistentID          string `json:"persistent_id"`
	OriginalPositions     []int  `json:"original_positions"`
	FinalOldPositions     []int  `json:"final_old_positions"`
	FinalNewPositions     []int  `json:"final_new_positions"`
	FinalTrackCount       int    `json:"final_track_count"`
	PlaybackDataValid     bool   `json:"playback_data_valid"`
	ExactPositionRestored bool   `json:"exact_position_restored"`
}

type ReplaceStagedResult struct {
	SchemaVersion         int                         `json:"schema_version"`
	StartedAt             time.Time                   `json:"started_at"`
	FinishedAt            time.Time                   `json:"finished_at"`
	Phase                 string                      `json:"phase"`
	Error                 string                      `json:"error,omitempty"`
	OldPersistentID       string                      `json:"old_persistent_id"`
	OldDeleted            bool                        `json:"old_deleted"`
	NewPersistentID       string                      `json:"new_persistent_id"`
	NewTrackStillPresent  bool                        `json:"new_track_still_present"`
	NewLocation           string                      `json:"new_location"`
	NewLocationSHA256     string                      `json:"new_location_sha256"`
	NewDecodeChecked      bool                        `json:"new_decode_checked"`
	NewCloudStatus        string                      `json:"new_cloud_status"`
	PlaylistResults       []PlaylistReplacementResult `json:"playlist_results"`
	ExactOrderWorkPending bool                        `json:"exact_order_work_pending"`
	CloudSettleVerified   bool                        `json:"cloud_settle_verified"`
}

type AudioFile struct {
	Source        string    `json:"source"`
	Path          string    `json:"path"`
	RelativePath  string    `json:"relative_path"`
	Size          int64     `json:"size"`
	ModifiedAt    time.Time `json:"modified_at"`
	Extension     string    `json:"extension"`
	Title         string    `json:"title,omitempty"`
	Artist        string    `json:"artist,omitempty"`
	AlbumArtist   string    `json:"album_artist,omitempty"`
	Album         string    `json:"album,omitempty"`
	Genre         string    `json:"genre,omitempty"`
	Year          int       `json:"year,omitempty"`
	TrackNumber   int       `json:"track_number,omitempty"`
	TrackCount    int       `json:"track_count,omitempty"`
	DiscNumber    int       `json:"disc_number,omitempty"`
	DiscCount     int       `json:"disc_count,omitempty"`
	DurationMS    int64     `json:"duration_ms,omitempty"`
	MetadataError string    `json:"metadata_error,omitempty"`
}

type MusicLibrary struct {
	ApplicationVersion string              `json:"application_version"`
	ExportedAt         time.Time           `json:"exported_at"`
	MusicFolder        string              `json:"music_folder"`
	PersistentID       string              `json:"persistent_id"`
	Tracks             map[int]*MusicTrack `json:"tracks"`
	Playlists          []MusicPlaylist     `json:"playlists"`
}

type MusicTrack struct {
	TrackID             int       `json:"track_id" plist:"Track ID"`
	PersistentID        string    `json:"persistent_id" plist:"Persistent ID"`
	DatabaseID          int64     `json:"database_id,omitempty" plist:"-"`
	Name                string    `json:"name" plist:"Name"`
	Artist              string    `json:"artist,omitempty" plist:"Artist"`
	AlbumArtist         string    `json:"album_artist,omitempty" plist:"Album Artist"`
	AlbumRating         int       `json:"album_rating,omitempty" plist:"Album Rating"`
	AlbumRatingComputed bool      `json:"album_rating_computed,omitempty" plist:"Album Rating Computed"`
	ArtworkCount        int       `json:"artwork_count,omitempty" plist:"Artwork Count"`
	Composer            string    `json:"composer,omitempty" plist:"Composer"`
	Comment             string    `json:"comment,omitempty" plist:"Comments"`
	Album               string    `json:"album,omitempty" plist:"Album"`
	Genre               string    `json:"genre,omitempty" plist:"Genre"`
	Kind                string    `json:"kind,omitempty" plist:"Kind"`
	CloudStatus         string    `json:"cloud_status,omitempty" plist:"-"`
	Size                int64     `json:"size,omitempty" plist:"Size"`
	DurationMS          int64     `json:"duration_ms,omitempty" plist:"Total Time"`
	DiscNumber          int       `json:"disc_number,omitempty" plist:"Disc Number"`
	DiscCount           int       `json:"disc_count,omitempty" plist:"Disc Count"`
	TrackNumber         int       `json:"track_number,omitempty" plist:"Track Number"`
	TrackCount          int       `json:"track_count,omitempty" plist:"Track Count"`
	Year                int       `json:"year,omitempty" plist:"Year"`
	BitRate             int       `json:"bit_rate,omitempty" plist:"Bit Rate"`
	Normalization       int       `json:"normalization,omitempty" plist:"Normalization"`
	SampleRate          int       `json:"sample_rate,omitempty" plist:"Sample Rate"`
	DateModified        time.Time `json:"date_modified,omitempty" plist:"Date Modified"`
	DateAdded           time.Time `json:"date_added,omitempty" plist:"Date Added"`
	PlayCount           int       `json:"play_count,omitempty" plist:"Play Count"`
	PlayDate            int64     `json:"play_date_unix,omitempty" plist:"Play Date"`
	PlayDateUTC         time.Time `json:"play_date_utc,omitempty" plist:"Play Date UTC"`
	SkipCount           int       `json:"skip_count,omitempty" plist:"Skip Count"`
	SkipDate            time.Time `json:"skip_date,omitempty" plist:"Skip Date"`
	ReleaseDate         time.Time `json:"release_date,omitempty" plist:"Release Date"`
	SortAlbum           string    `json:"sort_album,omitempty" plist:"Sort Album"`
	Rating              int       `json:"rating,omitempty" plist:"Rating"`
	Favorited           bool      `json:"favorited,omitempty" plist:"Loved"`
	Compilation         bool      `json:"compilation,omitempty" plist:"Compilation"`
	Disabled            bool      `json:"disabled,omitempty" plist:"Disabled"`
	Purchased           bool      `json:"purchased,omitempty" plist:"Purchased"`
	TrackType           string    `json:"track_type,omitempty" plist:"Track Type"`
	LocationURL         string    `json:"location_url,omitempty" plist:"Location"`
	LocationPath        string    `json:"location_path,omitempty" plist:"-"`
	LocalExists         bool      `json:"local_exists" plist:"-"`
}

type MusicPlaylist struct {
	Name               string              `json:"name" plist:"Name"`
	PlaylistID         int                 `json:"playlist_id,omitempty" plist:"Playlist ID"`
	PersistentID       string              `json:"persistent_id,omitempty" plist:"Playlist Persistent ID"`
	ParentPersistentID string              `json:"parent_persistent_id,omitempty" plist:"Parent Persistent ID"`
	DistinguishedKind  int                 `json:"distinguished_kind,omitempty" plist:"Distinguished Kind"`
	Folder             bool                `json:"folder,omitempty" plist:"Folder"`
	Master             bool                `json:"master,omitempty" plist:"Master"`
	Music              bool                `json:"music,omitempty" plist:"Music"`
	Visible            bool                `json:"visible,omitempty" plist:"Visible"`
	SmartInfo          []byte              `json:"-" plist:"Smart Info"`
	SmartCriteria      []byte              `json:"-" plist:"Smart Criteria"`
	Items              []MusicPlaylistItem `json:"items,omitempty" plist:"Playlist Items"`
}

func (p MusicPlaylist) IsSmart() bool {
	return len(p.SmartInfo) != 0 || len(p.SmartCriteria) != 0
}

func (p MusicPlaylist) IsUserPlaylist() bool {
	return !p.Master && !p.Music && p.DistinguishedKind == 0
}

type MusicPlaylistItem struct {
	TrackID int `json:"track_id" plist:"Track ID"`
}

type CloudSnapshot struct {
	CapturedAt    string   `json:"captured_at"`
	LibraryName   string   `json:"library_name"`
	Count         int      `json:"count"`
	PersistentIDs []string `json:"persistent_ids"`
	DatabaseIDs   []int64  `json:"database_ids"`
	CloudStatuses []string `json:"cloud_statuses"`
	Kinds         []string `json:"kinds"`
	LiveLocations []string `json:"live_locations,omitempty"`
}

type AndroidPlaylist struct {
	Name          string   `json:"name"`
	Path          string   `json:"path"`
	Entries       []string `json:"entries"`
	Missing       []string `json:"missing"`
	UnsafeEntries []string `json:"unsafe_entries"`
}

type MatchCandidate struct {
	Path         string `json:"path"`
	RelativePath string `json:"relative_path"`
	Score        int    `json:"score"`
	Reasons      string `json:"reasons"`
}

type MatchResult struct {
	Confidence   string           `json:"confidence"`
	Best         *MatchCandidate  `json:"best,omitempty"`
	Alternatives []MatchCandidate `json:"alternatives,omitempty"`
}

type PlaylistMembership struct {
	PlaylistName         string `json:"playlist_name"`
	PlaylistPersistentID string `json:"playlist_persistent_id"`
	Position             int    `json:"position"`
}

type TrackAudit struct {
	Track              *MusicTrack          `json:"track"`
	State              string               `json:"state"`
	Recommendation     string               `json:"recommendation"`
	Reason             string               `json:"reason"`
	MediaMatch         MatchResult          `json:"media_match"`
	BackupMatch        MatchResult          `json:"backup_match"`
	PlaylistMembership []PlaylistMembership `json:"playlist_membership,omitempty"`
}

type PathComparison struct {
	BackupRelativePath string      `json:"backup_relative_path"`
	BackupPath         string      `json:"backup_path"`
	ExactPathInMedia   bool        `json:"exact_path_in_media"`
	EquivalentInMedia  MatchResult `json:"equivalent_in_media"`
}

type AuditSummary struct {
	RunID                         string         `json:"run_id"`
	StartedAt                     time.Time      `json:"started_at"`
	FinishedAt                    time.Time      `json:"finished_at"`
	ReadOnly                      bool           `json:"read_only"`
	MediaFiles                    int            `json:"media_files"`
	BackupFiles                   int            `json:"backup_files"`
	BackupExactPathInMedia        int            `json:"backup_exact_path_in_media"`
	BackupPathAbsentFromMedia     int            `json:"backup_path_absent_from_media"`
	BackupEquivalentElsewhere     int            `json:"backup_equivalent_elsewhere"`
	MusicTracks                   int            `json:"music_tracks"`
	MusicPlaylists                int            `json:"music_playlists"`
	AndroidPlaylists              int            `json:"android_playlists"`
	AndroidPlaylistEntries        int            `json:"android_playlist_entries"`
	AndroidPlaylistMissingEntries int            `json:"android_playlist_missing_entries"`
	TrackStates                   map[string]int `json:"track_states"`
	Recommendations               map[string]int `json:"recommendations"`
	CloudStatuses                 map[string]int `json:"cloud_statuses"`
	MetadataErrors                map[string]int `json:"metadata_errors"`
}

type AuditResult struct {
	Summary          AuditSummary      `json:"summary"`
	Config           AuditConfig       `json:"config"`
	Library          *MusicLibrary     `json:"library,omitempty"`
	Tracks           []TrackAudit      `json:"tracks,omitempty"`
	PathComparisons  []PathComparison  `json:"path_comparisons"`
	AndroidPlaylists []AndroidPlaylist `json:"android_playlists"`
	InputSHA256      map[string]string `json:"input_sha256"`
}
