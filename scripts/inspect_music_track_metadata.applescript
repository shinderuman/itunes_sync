on run argv
	if (count of argv) is not 1 then error "Persistent IDを1件指定してください"
	set targetPID to item 1 of argv
	tell application "Music"
		set matches to every track of library playlist 1 whose persistent ID is targetPID
		if (count of matches) is not 1 then error "対象曲を一意に取得できません"
		set targetTrack to item 1 of matches
		set targetLocation to ""
		try
			set targetLocation to POSIX path of (get location of targetTrack)
		end try
		return (persistent ID of targetTrack) & tab & (name of targetTrack) & tab & (artist of targetTrack) & tab & (album of targetTrack) & tab & (album artist of targetTrack) & tab & (composer of targetTrack) & tab & (comment of targetTrack) & tab & (genre of targetTrack) & tab & ((disc number of targetTrack) as text) & tab & ((disc count of targetTrack) as text) & tab & ((track number of targetTrack) as text) & tab & ((track count of targetTrack) as text) & tab & ((year of targetTrack) as text) & tab & ((compilation of targetTrack) as text) & tab & ((played count of targetTrack) as text) & tab & ((skipped count of targetTrack) as text) & tab & ((rating of targetTrack) as text) & tab & ((favorited of targetTrack) as text) & tab & (sort album of targetTrack) & tab & targetLocation
	end tell
end run
