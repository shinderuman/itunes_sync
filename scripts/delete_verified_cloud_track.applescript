on run argv
	set targetPID to item 1 of argv
	set expectedName to item 2 of argv
	set expectedStatus to item 3 of argv
	set membershipArgCount to (count of argv) - 3
	set expectedMembershipCount to membershipArgCount div 2
	if (expectedMembershipCount * 2) is not membershipArgCount then error "所属プレイリストIDと位置は組で指定してください"
	tell application "Music"
		set targetMatches to every track of library playlist 1 whose persistent ID is targetPID
		if (count of targetMatches) is not 1 then error "削除対象を一意に取得できません"
		set targetTrack to item 1 of targetMatches
		if class of targetTrack is not shared track then error "削除対象はshared trackではありません"
		if name of targetTrack is not expectedName then error "曲名が計画時から変化しました"
		if ((cloud status of targetTrack) as text) is not expectedStatus then error "クラウド状態が計画時から変化しました"
		set targetLocation to ""
		try
			set locationAlias to get location of targetTrack
			set targetLocation to POSIX path of locationAlias
		end try
		if targetLocation is not "" then error "削除対象にローカル場所があるため削除しません"
		set argIndex to 4
		repeat while argIndex <= (count of argv)
			set expectedPlaylistPID to item argIndex of argv
			set expectedPosition to (item (argIndex + 1) of argv) as integer
			set playlistMatches to every user playlist whose persistent ID is expectedPlaylistPID
			if (count of playlistMatches) is not 1 then error "対象プレイリストを一意に取得できません"
			set targetPlaylist to item 1 of playlistMatches
			if expectedPosition < 1 or expectedPosition > (count of tracks of targetPlaylist) then error "対象位置がプレイリスト範囲外です"
			if persistent ID of (track expectedPosition of targetPlaylist) is not targetPID then error "対象曲の位置が計画時から変化しました"
			if (count of (every track of targetPlaylist whose persistent ID is targetPID)) is not 1 then error "対象プレイリスト内の出現回数が1ではありません"
			set argIndex to argIndex + 2
		end repeat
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
		if membershipCount is not expectedMembershipCount or occurrenceCount is not expectedMembershipCount then error "プレイリスト所属が計画時から変化しました"
		delete targetTrack
		return targetPID & tab & expectedName & tab & (expectedMembershipCount as text)
	end tell
end run
