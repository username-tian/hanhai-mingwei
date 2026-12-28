package store

import (
	"context"
	"errors"
	"regexp"
	"strings"

	"gorm.io/gorm"

	"hanhai-mingwei/internal/dao"
	"hanhai-mingwei/internal/docgen"
	"hanhai-mingwei/internal/docgen/clientsvc"
	"hanhai-mingwei/internal/entity"
)

var (
	designHex            = regexp.MustCompile(`^#[a-fA-F0-9]{6}$`)
	previousDesign       = regexp.MustCompile(`(?:^|[，。；,;\s])(?:请|请帮我|并|继续|再)?(?:沿用|复用|套用|参照|参考|使用|用)(?:上一份|上份|上一版|刚才那份)(?:文档|报告|演示稿|PPT)?的?(?:样式|风格|配色|设计|版式)`)
	ErrDesignUnavailable = errors.New("当前会话没有可沿用样式的文件，请指定主题后重试")
)

// ValidTeamDesign admits only built-in offline styles. No HTML, file path,
// font URL, free-form instructions or document content can be stored.
func ValidTeamDesign(row *entity.TenantDocumentDesign) bool {
	return row != nil && (row.Theme == "" || docgen.ThemeID(row.Theme) == row.Theme) &&
		(row.Fonts == "" || row.Fonts == "serif" || row.Fonts == "sans") &&
		((row.Primary == "" && row.Accent == "") ||
			(designHex.MatchString(row.Primary) && designHex.MatchString(row.Accent) && !strings.EqualFold(row.Primary, row.Accent)))
}

func (s *Store) designFor(ctx context.Context, conversation Conversation, req docgen.Request, made string, format docgen.Format) (*docgen.Design, error) {
	switch format {
	case docgen.FormatPPTX, docgen.FormatPPTXImages, docgen.FormatDOCX, docgen.FormatPDF:
	default:
		return nil, nil
	}
	userID, tenantID := identity(ctx)
	words := req.UserText
	if words == "" && made == writtenByModel {
		words = req.Text
	}
	// Never infer a request for reuse from the body of a verbatim export.
	if previousDesign.MatchString(words) {
		if strings.TrimSpace(conversation.SessionID) == "" {
			return nil, ErrDesignUnavailable
		}
		id, err := s.dao.LatestReadyID(ctx, dao.DB, tenantID, userID, conversation.SessionID, conversation.CanvasID)
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrDesignUnavailable
		}
		if err != nil {
			return nil, err
		}
		row, err := s.load(ctx, id)
		if err != nil || row.SessionID != conversation.SessionID || row.CanvasID != conversation.CanvasID || finished(row) != nil {
			return nil, ErrDesignUnavailable
		}
		content, err := contentOf(row)
		if err != nil || content.Path == docgen.PathText || content.Path == docgen.PathSheet {
			return nil, ErrDesignUnavailable
		}
		look := docgen.Design{}
		if content.Design != nil {
			look = *content.Design
		}
		if look.Theme == "" {
			look.Theme = docgen.ThemeID(content.Theme)
		}
		if look == (docgen.Design{}) {
			return nil, ErrDesignUnavailable
		}
		return &look, nil
	}
	if !s.teamDesigns {
		return nil, nil
	}
	row, err := dao.TeamDocumentDesign(ctx, dao.DB, tenantID)
	if err != nil {
		return nil, err
	}
	if !ValidTeamDesign(row) {
		return nil, nil
	}
	look := docgen.Design{Theme: row.Theme, Fonts: row.Fonts}
	if row.Primary != "" {
		look.Brand = &clientsvc.Brand{Primary: row.Primary, Accent: row.Accent}
	}
	if look == (docgen.Design{}) {
		return nil, nil
	}
	return &look, nil
}
