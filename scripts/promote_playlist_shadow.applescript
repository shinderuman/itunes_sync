on run argv
	set sourcePID to item 1 of argv
	set shadowPID to item 2 of argv
	set candidatePID to item 3 of argv
	set sourceName to item 4 of argv
	set shadowName to item 5 of argv
	set backupName to item 6 of argv
	set expectedSourceCount to (item 7 of argv) as integer
	set expectedShadowCount to (item 8 of argv) as integer
	set candidatePosition to (item 9 of argv) as integer
	tell application "Music"
		set sourceMatches to every user playlist whose persistent ID is sourcePID
		set shadowMatches to every user playlist whose persistent ID is shadowPID
		if (count of sourceMatches) is not 1 then error "元プレイリストを一意に取得できません"
		if (count of shadowMatches) is not 1 then error "復元検証プレイリストを一意に取得できません"
		set sourcePlaylist to item 1 of sourceMatches
		set shadowPlaylist to item 1 of shadowMatches
		if (name of sourcePlaylist) is not sourceName then error "元プレイリスト名が計画時から変化しました"
		if (name of shadowPlaylist) is not shadowName then error "復元検証プレイリスト名が計画時から変化しました"
		if (count of tracks of sourcePlaylist) is not expectedSourceCount then error "元プレイリスト件数が計画時から変化しました"
		if (count of tracks of shadowPlaylist) is not expectedShadowCount then error "復元検証プレイリスト件数が計画時から変化しました"
		if persistent ID of (track candidatePosition of shadowPlaylist) is not candidatePID then error "復元曲の位置が計画と一致しません"
		if (count of (every track of shadowPlaylist whose persistent ID is candidatePID)) is not 1 then error "復元曲の出現回数が1ではありません"
		if (count of (every track of sourcePlaylist whose persistent ID is candidatePID)) is not 0 then error "元プレイリストに復元曲が混入しています"
		set sourceParent to parent of sourcePlaylist
		set shadowParent to parent of shadowPlaylist
		if persistent ID of sourceParent is not persistent ID of shadowParent then error "親フォルダが一致しません"
		if (count of (every user playlist whose name is backupName)) is not 0 then error "退避先と同名のプレイリストが既に存在します"
		set name of sourcePlaylist to backupName
		set name of shadowPlaylist to sourceName
		return (persistent ID of sourcePlaylist) & tab & (name of sourcePlaylist) & tab & (persistent ID of shadowPlaylist) & tab & (name of shadowPlaylist)
	end tell
end run
