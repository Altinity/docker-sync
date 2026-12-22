package cmd

import (
	"context"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	dockersync "github.com/Altinity/docker-sync"
	"github.com/Altinity/docker-sync/config"
	"github.com/Altinity/docker-sync/structs"
	"github.com/rs/zerolog/log"
	"github.com/spf13/cobra"
	"gopkg.in/yaml.v3"
)

type syncImage struct {
	Source      string   `yaml:"source"`
	Targets     []string `yaml:"targets"`
	Tags        []string `yaml:"tags"`
	MutableTags []string `yaml:"mutableTags"`
	IgnoredTags []string `yaml:"ignoredTags"`
	Purge       bool     `yaml:"purge"`
	DigestCheck *bool    `yaml:"digestCheck"`
}

type syncAuth struct {
	Username string `yaml:"username"`
	Password string `yaml:"password"`
	Token    string `yaml:"token"`
	Helper   string `yaml:"helper"`
}

type syncRegistry struct {
	Auth syncAuth `yaml:"auth"`
	Name string   `yaml:"name"`
	URL  string   `yaml:"url"`
}

type syncConfig struct {
	Ecr struct {
		Region string `yaml:"region"`
	} `yaml:"ecr"`
	Sync struct {
		Images     []syncImage    `yaml:"images"`
		Registries []syncRegistry `yaml:"registries"`
	} `yaml:"sync"`
}

var syncCmd = &cobra.Command{
	Use:   "sync",
	Short: "Sync a single image",
	RunE: func(cmd *cobra.Command, args []string) error {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()

		c := make(chan os.Signal, 1)
		signal.Notify(c, syscall.SIGINT, syscall.SIGTERM)
		go func() {
			<-c
			cancel()
			time.Sleep(1 * time.Second)
			os.Exit(0)
		}()

		log.Info().Msg("Starting Docker Sync")

		cnf := syncConfig{}
		cnf.Ecr.Region, _ = cmd.Flags().GetString("ecr-region")

		source, _ := cmd.Flags().GetString("source")
		target, _ := cmd.Flags().GetString("target")
		tags, _ := cmd.Flags().GetStringSlice("tags")
		mutableTags, _ := cmd.Flags().GetStringSlice("mutable-tags")
		ignoredTags, _ := cmd.Flags().GetStringSlice("ignored-tags")
		purge, _ := cmd.Flags().GetBool("purge")
		digestCheck, _ := cmd.Flags().GetBool("digest-check")

		cnf.Sync.Images = append(cnf.Sync.Images, syncImage{
			Source:      source,
			Targets:     []string{target},
			Tags:        tags,
			MutableTags: mutableTags,
			IgnoredTags: ignoredTags,
			Purge:       purge,
			DigestCheck: &digestCheck,
		})

		var registries []syncRegistry

		sourceHelper, _ := cmd.Flags().GetString("source-helper")
		sourcePassword, _ := cmd.Flags().GetString("source-password")
		sourceToken, _ := cmd.Flags().GetString("source-token")
		sourceUsername, _ := cmd.Flags().GetString("source-username")

		targetHelper, _ := cmd.Flags().GetString("target-helper")
		targetPassword, _ := cmd.Flags().GetString("target-password")
		targetToken, _ := cmd.Flags().GetString("target-token")
		targetUsername, _ := cmd.Flags().GetString("target-username")

		imgHelper := structs.Image{}

		sourceUrl := imgHelper.GetRegistry(source)

		if sourceUrl != "" && (sourceUsername != "" || sourcePassword != "" || sourceToken != "" || sourceHelper != "") {
			registries = append(registries, syncRegistry{
				Auth: syncAuth{
					Username: sourceUsername,
					Password: sourcePassword,
					Token:    sourceToken,
					Helper:   sourceHelper,
				},
				Name: "source",
				URL:  sourceUrl,
			})
		}

		var targetUrl string
		if strings.HasPrefix(target, "r2:") || strings.HasPrefix(target, "s3:") {
			fields := strings.Split(target, ":")
			targetUrl = strings.Join(fields[:3], ":")
		} else {
			targetUrl = imgHelper.GetRegistry(target)
		}

		if targetUrl != "" && (targetUsername != "" || targetPassword != "" || targetToken != "" || targetHelper != "") {
			registries = append(registries, syncRegistry{
				Auth: syncAuth{
					Username: targetUsername,
					Password: targetPassword,
					Token:    targetToken,
					Helper:   targetHelper,
				},
				Name: "target",
				URL:  targetUrl,
			})
		}

		cnf.Sync.Registries = registries

		tmpDir, err := os.MkdirTemp(os.TempDir(), "docker-sync")
		if err != nil {
			log.Fatal().Err(err).Msg("Failed to create temporary directory")
		}
		defer os.RemoveAll(tmpDir)

		b, err := yaml.Marshal(cnf)
		if err != nil {
			log.Fatal().Err(err).Msg("Failed to marshal configuration")
		}

		if err := os.WriteFile(filepath.Join(tmpDir, "config.yaml"), b, 0o644); err != nil {
			log.Fatal().Err(err).Msg("Failed to write configuration")
		}

		if err := config.InitConfig(filepath.Join(tmpDir, "config.yaml")); err != nil {
			log.Fatal().Err(err).Msg("Failed to initialize config")
		}

		dockersync.Reload()

		images := config.SyncImages.Images()

		if err := dockersync.RunOnce(ctx, images); err != nil {
			log.Error().
				Stack().
				Err(err).
				Msg("Error running Docker Sync")

			return err
		}

		log.Info().Msg("Shutting down Docker Sync")

		return nil
	},
}

func init() {
	rootCmd.AddCommand(syncCmd)

	syncCmd.Flags().StringP("source", "s", "", "Source image")
	syncCmd.Flags().StringP("target", "t", "", "Target images")

	syncCmd.MarkFlagRequired("source")
	syncCmd.MarkFlagRequired("target")

	syncCmd.Flags().StringSliceP("tags", "o", []string{}, "Sync only these tags")
	syncCmd.Flags().StringSliceP("mutable-tags", "m", []string{}, "Mutable tags")
	syncCmd.Flags().StringSliceP("ignored-tags", "i", []string{}, "Ignored tags")
	syncCmd.Flags().Bool("digest-check", true, "Compare manifest digests before skipping tags that already exist in the target")

	syncCmd.Flags().StringP("ecr-region", "", os.Getenv("AWS_REGION"), "AWS region for ECR")

	syncCmd.Flags().StringP("source-helper", "", os.Getenv("DOCKER_SYNC_SOURCE_HELPER"), "Source registry helper")
	syncCmd.Flags().StringP("source-password", "", os.Getenv("DOCKER_SYNC_SOURCE_PASSWORD"), "Source registry password")
	syncCmd.Flags().StringP("source-token", "", os.Getenv("DOCKER_SYNC_SOURCE_TOKEN"), "Source registry token")
	syncCmd.Flags().StringP("source-username", os.Getenv("DOCKER_SYNC_SOURCE_USERNAME"), "", "Source registry username")

	syncCmd.Flags().StringP("target-helper", "", os.Getenv("DOCKER_SYNC_TARGET_HELPER"), "target registry helper")
	syncCmd.Flags().StringP("target-password", "", os.Getenv("DOCKER_SYNC_TARGET_PASSWORD"), "target registry password")
	syncCmd.Flags().StringP("target-token", "", os.Getenv("DOCKER_SYNC_TARGET_TOKEN"), "target registry token")
	syncCmd.Flags().StringP("target-username", os.Getenv("DOCKER_SYNC_TARGET_USERNAME"), "", "target registry username")

	syncCmd.Flags().BoolP("purge", "p", false, "Purge tags not in the source registry")

	// For more registries and advanced options, please use a configuration file
}
