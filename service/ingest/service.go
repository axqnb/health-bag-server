package ingest

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"

	"health-bag-server/config"
	"health-bag-server/service/bag"
)

// Start 组装并运行文件导入服务，直到收到取消信号。
func Start(ctx context.Context, cfg config.Config, store Saver) error {
	if !cfg.DeleteBagAfterImport {
		if err := validateBackupLocations(cfg.Inputs); err != nil {
			return err
		}
	}
	reader := bag.Reader{MaxBytes: cfg.MaxBagBytes, MaxMessages: cfg.MaxMessages}
	processor := &Processor{Reader: reader, Store: store, Config: cfg}
	runner := Runner{Config: cfg, Handler: processor}
	info("健康数据服务已启动：接收目录数=%d，并发任务数=%d，扫描间隔=%g秒，文件稳定等待=%g秒，失败重试间隔=%g秒，入库后删除原始bag=%t", len(cfg.Inputs), cfg.Workers, cfg.ScanSeconds, cfg.StableSeconds, cfg.RetrySeconds, cfg.DeleteBagAfterImport)
	err := runner.Run(ctx)
	info("健康数据服务已停止")
	return err
}

func backupDirectory(inputRoot string, robotID int64) string {
	return filepath.Join(filepath.Dir(inputRoot), fmt.Sprintf("robot_%d_backup", robotID))
}

func validateBackupLocations(inputs []config.Input) error {
	roots := make([]string, len(inputs))
	for i, input := range inputs {
		root, err := filepath.EvalSymlinks(input.Directory)
		if err != nil {
			return fmt.Errorf("无法确定接收目录 %s：%w", input.Directory, err)
		}
		roots[i], err = filepath.Abs(root)
		if err != nil {
			return err
		}
	}
	for i, input := range inputs {
		backup := backupDirectory(roots[i], input.RobotID)
		for _, root := range roots {
			if strings.EqualFold(root, backup) || contained(root, backup) || contained(backup, root) {
				return fmt.Errorf("备份目录与接收目录重叠：备份目录=%s，接收目录=%s", backup, root)
			}
		}
	}
	return nil
}
