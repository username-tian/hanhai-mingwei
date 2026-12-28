#!/bin/bash

# 瀚海明微 Data Migration Script
# Usage: ./migration.sh [-p project_name] [backup|restore] [backup_folder]
#
# This script helps you backup and restore 瀚海明微 Docker volumes: every
# volume the Compose project has, whichever search engine, cache, queue, and
# log store the deployment enabled.

set -e  # Exit on any error
# Instead, we'll handle errors manually for better debugging experience

# Default values
DEFAULT_BACKUP_FOLDER="backup"
DEFAULT_PROJECT_NAME="docker"
# Every volume docker-compose-base.yml defines. A deployment has only the ones
# of the services it enabled; the others are skipped.
VOLUME_BASES=(
    "mysql_data" "minio_data" "redis_data" "esdata01" "osdata39" "infinity_data"
    "serenedb_data" "ob_data" "seekdb_data" "vastbase_data" "opengauss_data"
    "kvrocks_data" "tei_data" "kibana_data" "nats_data" "clickhouse_data"
)
# A deployment cannot be brought back from a backup without these.
REQUIRED_VOLUME_BASES=("mysql_data" "minio_data")

# Build volume names from project name and base names
build_volume_names() {
    VOLUMES=()
    for base in "${VOLUME_BASES[@]}"; do
        VOLUMES+=("${PROJECT_NAME}_${base}")
    done
}

# Prints the name of the archive that holds volume in backup_folder, or
# nothing when the folder has none. A backup is written as one archive per
# volume, named after it; backups written before every volume was covered
# keep the four names they were given then.
archive_of() {
    local backup_folder=$1
    local volume=$2
    if [ -f "$backup_folder/$volume.tar.gz" ]; then
        echo "$volume.tar.gz"
        return 0
    fi
    case "$volume" in
        "${PROJECT_NAME}_mysql_data") echo "mysql_backup.tar.gz" ;;
        "${PROJECT_NAME}_minio_data") echo "minio_backup.tar.gz" ;;
        "${PROJECT_NAME}_redis_data") echo "redis_backup.tar.gz" ;;
        "${PROJECT_NAME}_esdata01") echo "es_backup.tar.gz" ;;
        *) return 1 ;;
    esac
}

# Succeeds when backup_folder holds an archive for volume.
has_archive() {
    local archive
    archive=$(archive_of "$1" "$2") || true
    [ -n "$archive" ] && [ -f "$1/$archive" ]
}

# Function to display help information
show_help() {
    echo "瀚海明微 Data Migration Tool"
    echo ""
    echo "USAGE:"
    echo "  $0 [-p project_name] <operation> [backup_folder]"
    echo ""
    echo "OPERATIONS:"
    echo "  backup   - Archive every 瀚海明微 data volume this deployment has (see below)"
    echo "  restore  - Restore 瀚海明微 data volumes from a backup"
    echo "  help     - Show this help message"
    echo ""
    echo "OPTIONS:"
    echo "  -p project_name  - Docker Compose project name (default: '$DEFAULT_PROJECT_NAME')"
    echo "                     Use this when you started 瀚海明微 with 'docker compose -p <name>'"
    echo ""
    echo "PARAMETERS:"
    echo "  backup_folder    - Name of backup folder (default: '$DEFAULT_BACKUP_FOLDER')"
    echo ""
    echo "EXAMPLES:"
    echo "  $0 backup                        # Backup with default project name 'docker'"
    echo "  $0 backup my_backup              # Backup to './my_backup' folder"
    echo "  $0 restore                       # Restore from './backup' folder"
    echo "  $0 restore my_backup             # Restore from './my_backup' folder"
    echo "  $0 -p hanhai-mingwei backup             # Backup volumes for project 'hanhai-mingwei'"
    echo "  $0 -p hanhai-mingwei restore my_backup  # Restore volumes for project 'hanhai-mingwei'"
    echo ""
    echo "DOCKER VOLUMES (with default project name '$DEFAULT_PROJECT_NAME'):"
    echo "  Metadata and objects:"
    echo "    - ${DEFAULT_PROJECT_NAME}_mysql_data     (MySQL database)"
    echo "    - ${DEFAULT_PROJECT_NAME}_minio_data     (MinIO object storage)"
    echo "  Search index, whichever DOC_ENGINE selected:"
    echo "    - ${DEFAULT_PROJECT_NAME}_esdata01, _osdata39, _infinity_data, _serenedb_data,"
    echo "      _ob_data, _seekdb_data, _vastbase_data, _opengauss_data"
    echo "  Cache, queue, usage data, and tools:"
    echo "    - ${DEFAULT_PROJECT_NAME}_redis_data, _kvrocks_data, _nats_data,"
    echo "      _clickhouse_data, _tei_data, _kibana_data"
    echo ""
    echo "  Only the volumes that exist in this deployment are archived, each as"
    echo "  '<volume>.tar.gz'. A backup without ${DEFAULT_PROJECT_NAME}_mysql_data and"
    echo "  ${DEFAULT_PROJECT_NAME}_minio_data is reported as incomplete, and"
    echo "  'restore' refuses a backup folder that lacks either archive."
    echo "  Bind-mounted directories (docker/hanhai-mingwei-logs among them) and"
    echo "  docker/.env are not volumes: copy them next to the backup yourself."
    echo ""
    echo "NOTE:"
    echo "  If you started 瀚海明微 with 'docker compose -p myproject up', the volume"
    echo "  names will be prefixed with 'myproject' instead of 'docker'. In that case,"
    echo "  use '-p myproject' with this script to match the correct volumes."
}

# Function to check if Docker is running
check_docker() {
    if ! docker info >/dev/null 2>&1; then
        echo "❌ Error: Docker is not running or not accessible"
        echo "Please start Docker and try again"
        exit 1
    fi
}

# Function to check if volume exists
volume_exists() {
    local volume_name=$1
    docker volume inspect "$volume_name" >/dev/null 2>&1
}

# Function to check if any containers are using the target volumes
check_containers_using_volumes() {
    echo "🔍 Checking for running containers that might be using target volumes..."

    # Get all running containers
    local running_containers=$(docker ps --format "{{.Names}}")

    if [ -z "$running_containers" ]; then
        echo "✅ No running containers found"
        return 0
    fi

    # Check each running container for volume usage
    local containers_using_volumes=()
    local volume_usage_details=()

    for container in $running_containers; do
        # Get container's mount information
        local mounts=$(docker inspect "$container" --format '{{range .Mounts}}{{.Source}}{{"|"}}{{end}}' 2>/dev/null || echo "")

        # Check if any of our target volumes are used by this container
        for volume in "${VOLUMES[@]}"; do
            if echo "$mounts" | grep -q "$volume"; then
                containers_using_volumes+=("$container")
                volume_usage_details+=("$container -> $volume")
                break
            fi
        done
    done

    # If any containers are using our volumes, show error and exit
    if [ ${#containers_using_volumes[@]} -gt 0 ]; then
        echo ""
        echo "❌ ERROR: Found running containers using target volumes!"
        echo ""
        echo "📋 Running containers status:"
        docker ps --format "table {{.Names}}\t{{.Status}}\t{{.Image}}"
        echo ""
        echo "🔗 Volume usage details:"
        for detail in "${volume_usage_details[@]}"; do
            echo "  - $detail"
        done
        echo ""
        if [ "$PROJECT_NAME" = "$DEFAULT_PROJECT_NAME" ]; then
            echo "🛑 SOLUTION: Stop the containers before performing backup/restore operations:"
            echo "   docker compose -f docker/<your-docker-compose-file>.yml down"
        else
            echo "🛑 SOLUTION: Stop the containers before performing backup/restore operations:"
            echo "   docker compose -p $PROJECT_NAME -f docker/<your-docker-compose-file>.yml down"
        fi
        echo ""
        echo "💡 After backup/restore, you can restart with the corresponding 'up -d' command."
        echo ""
        exit 1
    fi

    echo "✅ No containers are using target volumes, safe to proceed"
    return 0
}

# Function to confirm user action
confirm_action() {
    local message=$1
    echo -n "$message (y/N): "
    read -r response
    case "$response" in
        [yY]|[yY][eE][sS]) return 0 ;;
        *) return 1 ;;
    esac
}

# Function to perform backup
perform_backup() {
    local backup_folder=$1

    echo "🚀 Starting 瀚海明微 data backup..."
    echo "📁 Backup folder: $backup_folder"
    echo "🏷️  Project name: $PROJECT_NAME"
    echo ""

    # Check if any containers are using the volumes
    check_containers_using_volumes

    # Create backup folder if it doesn't exist
    mkdir -p "$backup_folder"

    local archived=0

    # Backup each volume this deployment has
    for volume in "${VOLUMES[@]}"; do
        if volume_exists "$volume"; then
            echo "📦 Backing up $volume..."
            docker run --rm \
                -v "$volume":/source:ro \
                -v "$(pwd)/$backup_folder":/backup \
                alpine tar czf "/backup/$volume.tar.gz" -C /source .
            archived=$((archived + 1))
            echo "✅ Successfully backed up $volume to $backup_folder/$volume.tar.gz"
        else
            echo "⚪ Volume $volume does not exist in this deployment, skipping..."
        fi
        echo ""
    done

    if [ "$archived" -eq 0 ]; then
        echo "❌ Error: None of the 瀚海明微 volumes exists under project name '$PROJECT_NAME'"
        echo "Start 瀚海明微 once, or pass its project name with -p."
        exit 1
    fi

    echo "🎉 Backup completed!"
    echo "📍 Backup location: $(pwd)/$backup_folder"

    # List backup files with sizes
    echo ""
    echo "📋 Backup files created:"
    for volume in "${VOLUMES[@]}"; do
        if [ -f "$backup_folder/$volume.tar.gz" ]; then
            local size=$(ls -lh "$backup_folder/$volume.tar.gz" | awk '{print $5}')
            echo "  - $volume.tar.gz ($size)"
        fi
    done

    for base in "${REQUIRED_VOLUME_BASES[@]}"; do
        if ! has_archive "$backup_folder" "${PROJECT_NAME}_${base}"; then
            echo ""
            echo "⚠️  Warning: ${PROJECT_NAME}_${base} was not archived. The backup is"
            echo "   incomplete and 'restore' will refuse this folder."
        fi
    done
}

# Function to perform restore
perform_restore() {
    local backup_folder=$1

    echo "🔄 Starting 瀚海明微 data restore..."
    echo "📁 Backup folder: $backup_folder"
    echo "🏷️  Project name: $PROJECT_NAME"
    echo ""

    # Check if any containers are using the volumes
    check_containers_using_volumes

    # Check if backup folder exists
    if [ ! -d "$backup_folder" ]; then
        echo "❌ Error: Backup folder '$backup_folder' does not exist"
        exit 1
    fi

    # The volumes a deployment cannot run without must all be in the backup
    local missing_volumes=()
    for base in "${REQUIRED_VOLUME_BASES[@]}"; do
        local volume="${PROJECT_NAME}_${base}"
        if ! has_archive "$backup_folder" "$volume"; then
            missing_volumes+=("$volume")
        fi
    done

    if [ ${#missing_volumes[@]} -gt 0 ]; then
        echo "❌ Error: The backup folder has no archive for:"
        for volume in "${missing_volumes[@]}"; do
            echo "  - $volume"
        done
        echo "Take a complete backup first, or pass the project name it was taken with (-p)."
        exit 1
    fi

    # Check for existing volumes and warn user
    local existing_volumes=()
    for volume in "${VOLUMES[@]}"; do
        if volume_exists "$volume"; then
            existing_volumes+=("$volume")
        fi
    done

    if [ ${#existing_volumes[@]} -gt 0 ]; then
        echo "⚠️  WARNING: The following Docker volumes already exist:"
        for volume in "${existing_volumes[@]}"; do
            echo "  - $volume"
        done
        echo ""
        echo "🔴 IMPORTANT: Restoring will OVERWRITE existing data!"
        echo "💡 Recommendation: Create a backup of your current data first:"
        echo "   $0 -p $PROJECT_NAME backup current_backup_$(date +%Y%m%d_%H%M%S)"
        echo ""

        if ! confirm_action "Do you want to continue with the restore operation?"; then
            echo "❌ Restore operation cancelled by user"
            exit 0
        fi
    fi

    # Create volumes and restore data
    for volume in "${VOLUMES[@]}"; do
        local archive
        archive=$(archive_of "$backup_folder" "$volume") || true
        if [ -z "$archive" ] || [ ! -f "$backup_folder/$archive" ]; then
            echo "⚪ No archive for $volume in this backup, leaving it as it is."
            echo ""
            continue
        fi

        echo "🔧 Restoring $volume..."

        # Create volume if it doesn't exist
        if ! volume_exists "$volume"; then
            echo "  📋 Creating Docker volume: $volume"
            docker volume create "$volume"
        else
            echo "  📋 Using existing Docker volume: $volume"
        fi

        # Restore data
        echo "  📥 Restoring data from $archive..."
        docker run --rm \
            -v "$volume":/target \
            -v "$(pwd)/$backup_folder":/backup:ro \
            alpine tar xzf "/backup/$archive" -C /target

        echo "✅ Successfully restored $volume"
        echo ""
    done

    echo "🎉 Restore completed successfully!"
    echo "💡 You can now start your 瀚海明微 services"
}

# Main script logic
main() {
    # Check if Docker is available
    check_docker

    # Parse -p flag
    PROJECT_NAME="$DEFAULT_PROJECT_NAME"
    while [ $# -gt 0 ]; do
        case "$1" in
            -p)
                if [ -z "${2:-}" ]; then
                    echo "❌ Error: -p requires a project name argument"
                    exit 1
                fi
                PROJECT_NAME="$2"
                shift 2
                ;;
            *)
                break
                ;;
        esac
    done

    # Build volume names based on project name
    build_volume_names

    # Parse remaining positional arguments
    local operation=${1:-}
    local backup_folder=${2:-$DEFAULT_BACKUP_FOLDER}

    # Handle help or no arguments
    if [ -z "$operation" ] || [ "$operation" = "help" ] || [ "$operation" = "-h" ] || [ "$operation" = "--help" ]; then
        show_help
        exit 0
    fi

    # Validate operation
    case "$operation" in
        backup)
            perform_backup "$backup_folder"
            ;;
        restore)
            perform_restore "$backup_folder"
            ;;
        *)
            echo "❌ Error: Invalid operation '$operation'"
            echo ""
            show_help
            exit 1
            ;;
    esac
}

# Run main function with all arguments
main "$@"
