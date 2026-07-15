on run argv
	set sourcePID to item 1 of argv
	set candidatePID to item 2 of argv
	set shadowName to item 3 of argv
	set parentPID to item 4 of argv
	set insertPosition to (item 5 of argv) as integer
	tell application "Music"
		set existingPlaylists to every user playlist whose name is shadowName
		if (count of existingPlaylists) is not 0 then error "同名の復元検証プレイリストが既に存在します"
		set sourcePlaylists to every user playlist whose persistent ID is sourcePID
		if (count of sourcePlaylists) is not 1 then error "元プレイリストを一意に取得できません"
		set sourcePlaylist to item 1 of sourcePlaylists
		set sourceCount to count of tracks of sourcePlaylist
		if insertPosition < 1 or insertPosition > (sourceCount + 1) then error "挿入位置が範囲外です"
		set candidateTracks to every file track of library playlist 1 whose persistent ID is candidatePID
		if (count of candidateTracks) is not 1 then error "復元曲を一意に取得できません"
		set candidateTrack to item 1 of candidateTracks
		set candidateLocation to POSIX path of (get location of candidateTrack)
		set shadowPlaylist to make new user playlist with properties {name:shadowName}
		if parentPID is not "" then
			set parentPlaylists to every playlist whose persistent ID is parentPID
			if (count of parentPlaylists) is not 1 then error "親フォルダを一意に取得できません"
			move shadowPlaylist to item 1 of parentPlaylists
		end if
		if insertPosition > 1 then
			set prefixEnd to insertPosition - 1
			duplicate (tracks 1 thru prefixEnd of sourcePlaylist) to shadowPlaylist
		end if
		duplicate candidateTrack to shadowPlaylist
		if insertPosition <= sourceCount then
			duplicate (tracks insertPosition thru sourceCount of sourcePlaylist) to shadowPlaylist
		end if
		return (persistent ID of shadowPlaylist) & tab & ((count of tracks of shadowPlaylist) as text) & tab & candidateLocation
	end tell
end run
