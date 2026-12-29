package library

// Expose the file system boundary to test adverse volumes and external writers.
type PackStorage = packStorage

func (disk packStorage) Pack(s *Service, gid string) (*PackResult, error) {
	return s.pack(gid, disk)
}

func (disk packStorage) StartWebP(s *Service, id string, gids []string, backupDir string) (string, error) {
	return s.startWebP(webPConvertPhase, id, gids, backupDir, disk)
}

func (disk packStorage) StartWebPTrial(s *Service, id string, gids []string) (string, error) {
	return s.startWebP(webPTrialPhase, id, gids, "", disk)
}
