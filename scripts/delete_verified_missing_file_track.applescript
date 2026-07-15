on run argv
	set targetPID to item 1 of argv
	set expectedName to item 2 of argv
	set expectedStatus to item 3 of argv
	tell application "Music"
		set targetMatches to every track of library playlist 1 whose persistent ID is targetPID
		if (count of targetMatches) is not 1 then error "削除対象を一意に取得できません"
		set targetTrack to item 1 of targetMatches
		if class of targetTrack is not file track then error "削除対象はfile trackではありません"
		if name of targetTrack is not expectedName then error "曲名が計画時から変化しました"
		if ((cloud status of targetTrack) as text) is not expectedStatus then error "クラウド状態が計画時から変化しました"
		set currentLocation to ""
		try
			set currentLocation to POSIX path of (get location of targetTrack)
		end try
		if currentLocation is not "" then error "削除対象にローカル場所が再出現しました"
		set occurrenceCount to 0
		set membershipCount to 0
		repeat with candidatePlaylist in every user playlist
			set isOrdinaryPlaylist to false
			try
				if (smart of candidatePlaylist is false) and (((special kind of candidatePlaylist) as text) is "none") then set isOrdinaryPlaylist to true
			end try
			if isOrdinaryPlaylist then
				set matchesInPlaylist to count of (every track of candidatePlaylist whose persistent ID is targetPID)
				if matchesInPlaylist > 0 then
					set membershipCount to membershipCount + 1
					set occurrenceCount to occurrenceCount + matchesInPlaylist
				end if
			end if
		end repeat
		if membershipCount is not 0 or occurrenceCount is not 0 then error "対象曲が通常プレイリストに所属しています"
		delete targetTrack
		return targetPID & tab & expectedName & tab & expectedStatus
	end tell
end run
