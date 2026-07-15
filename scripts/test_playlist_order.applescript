on run argv
	set sourcePID to item 1 of argv
	set candidatePID to item 2 of argv
	set testName to item 3 of argv
	tell application "Music"
		set existingPlaylists to every user playlist whose name is testName
		if (count of existingPlaylists) is not 0 then error "順序検証プレイリストが既に存在します"
		set sourcePlaylists to every user playlist whose persistent ID is sourcePID
		if (count of sourcePlaylists) is not 1 then error "元プレイリストを一意に取得できません"
		set sourcePlaylist to item 1 of sourcePlaylists
		set candidateTracks to every file track of library playlist 1 whose persistent ID is candidatePID
		if (count of candidateTracks) is not 1 then error "検証曲を一意に取得できません"
		set candidateTrack to item 1 of candidateTracks
		set testPlaylist to make new user playlist with properties {name:testName}
		duplicate (tracks 1 thru 3 of sourcePlaylist) to testPlaylist
		duplicate candidateTrack to testPlaylist
		duplicate (tracks 4 thru 6 of sourcePlaylist) to testPlaylist
		set resultIDs to persistent ID of every track of testPlaylist
		return {persistent ID of testPlaylist, resultIDs}
	end tell
end run
