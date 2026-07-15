on run argv
	if (count of argv) is not 20 then error "メタデータ引数は20件必要です"
	set targetPID to item 1 of argv
	set expectedLocation to item 2 of argv
	set expectedName to item 3 of argv
	set expectedArtist to item 4 of argv
	set expectedAlbum to item 5 of argv
	set expectedAlbumArtist to item 6 of argv
	set expectedComposer to item 7 of argv
	set expectedComment to item 8 of argv
	set expectedGenre to item 9 of argv
	set expectedDiscNumber to (item 10 of argv) as integer
	set expectedDiscCount to (item 11 of argv) as integer
	set expectedTrackNumber to (item 12 of argv) as integer
	set expectedTrackCount to (item 13 of argv) as integer
	set expectedYear to (item 14 of argv) as integer
	set expectedCompilation to (item 15 of argv) is "true"
	set expectedPlayCount to (item 16 of argv) as integer
	set expectedSkipCount to (item 17 of argv) as integer
	set expectedRating to (item 18 of argv) as integer
	set expectedFavorited to (item 19 of argv) is "true"
	set expectedSortAlbum to item 20 of argv
	tell application "Music"
		set matches to every track of library playlist 1 whose persistent ID is targetPID
		if (count of matches) is not 1 then error "対象曲を一意に取得できません"
		set targetTrack to item 1 of matches
		set currentLocation to ""
		try
			set currentLocation to POSIX path of (get location of targetTrack)
		end try
		if currentLocation is "" then error "対象曲にローカル音源がありません"
		if currentLocation is not expectedLocation then error "Music上の音源場所が計画から変化しました"

		try
			set name of targetTrack to expectedName
		on error messageText number messageNumber
			error "name: " & messageText number messageNumber
		end try
		try
			set artist of targetTrack to expectedArtist
		on error messageText number messageNumber
			error "artist: " & messageText number messageNumber
		end try
		try
			set album of targetTrack to expectedAlbum
		on error messageText number messageNumber
			error "album: " & messageText number messageNumber
		end try
		try
			set album artist of targetTrack to expectedAlbumArtist
		on error messageText number messageNumber
			error "album artist: " & messageText number messageNumber
		end try
		try
			set composer of targetTrack to expectedComposer
		on error messageText number messageNumber
			error "composer: " & messageText number messageNumber
		end try
		try
			set comment of targetTrack to expectedComment
		on error messageText number messageNumber
			error "comment: " & messageText number messageNumber
		end try
		try
			set genre of targetTrack to expectedGenre
		on error messageText number messageNumber
			error "genre: " & messageText number messageNumber
		end try
		try
			set disc number of targetTrack to expectedDiscNumber
		on error messageText number messageNumber
			error "disc number: " & messageText number messageNumber
		end try
		try
			set disc count of targetTrack to expectedDiscCount
		on error messageText number messageNumber
			error "disc count: " & messageText number messageNumber
		end try
		try
			set track number of targetTrack to expectedTrackNumber
		on error messageText number messageNumber
			error "track number: " & messageText number messageNumber
		end try
		try
			set track count of targetTrack to expectedTrackCount
		on error messageText number messageNumber
			error "track count: " & messageText number messageNumber
		end try
		try
			set year of targetTrack to expectedYear
		on error messageText number messageNumber
			error "year: " & messageText number messageNumber
		end try
		try
			set compilation of targetTrack to expectedCompilation
		on error messageText number messageNumber
			error "compilation: " & messageText number messageNumber
		end try
		try
			set played count of targetTrack to expectedPlayCount
		on error messageText number messageNumber
			error "played count: " & messageText number messageNumber
		end try
		try
			set skipped count of targetTrack to expectedSkipCount
		on error messageText number messageNumber
			error "skipped count: " & messageText number messageNumber
		end try
		try
			set rating of targetTrack to expectedRating
		on error messageText number messageNumber
			error "rating: " & messageText number messageNumber
		end try
		try
			set favorited of targetTrack to expectedFavorited
		on error messageText number messageNumber
			error "favorited: " & messageText number messageNumber
		end try
		try
			set sort album of targetTrack to expectedSortAlbum
		on error messageText number messageNumber
			error "sort album: " & messageText number messageNumber
		end try

		set finalLocation to ""
		try
			set finalLocation to POSIX path of (get location of targetTrack)
		end try
		return (persistent ID of targetTrack) & tab & (name of targetTrack) & tab & (artist of targetTrack) & tab & (album of targetTrack) & tab & (album artist of targetTrack) & tab & (composer of targetTrack) & tab & (comment of targetTrack) & tab & (genre of targetTrack) & tab & ((disc number of targetTrack) as text) & tab & ((disc count of targetTrack) as text) & tab & ((track number of targetTrack) as text) & tab & ((track count of targetTrack) as text) & tab & ((year of targetTrack) as text) & tab & ((compilation of targetTrack) as text) & tab & ((played count of targetTrack) as text) & tab & ((skipped count of targetTrack) as text) & tab & ((rating of targetTrack) as text) & tab & ((favorited of targetTrack) as text) & tab & (sort album of targetTrack) & tab & finalLocation
	end tell
end run
