package component

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"math"
	"mime"
	"mime/multipart"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	agentruntime "hanhai-mingwei/internal/agent/runtime"
	"hanhai-mingwei/internal/common"
	"hanhai-mingwei/internal/dao"
	"hanhai-mingwei/internal/entity"
	modelModule "hanhai-mingwei/internal/entity/models"
	"hanhai-mingwei/internal/gateway/client"
	"hanhai-mingwei/internal/gateway/protocol"
	"hanhai-mingwei/internal/ingestion/component/schema"
	"hanhai-mingwei/internal/parser/media"
	"hanhai-mingwei/internal/parser/parser"
	"hanhai-mingwei/internal/parser/tableutil"
	"hanhai-mingwei/internal/rag/prompts"
	"hanhai-mingwei/internal/utility"

	"go.uber.org/zap"
	"gorm.io/gorm"
)

// Failover sentinels for the PDF vision OCR dispatches: failures that say
// nothing about the selected model member's health must not flip a gp-
// reference's current member inactive.
var (
	// errOCRTaskPollTimeout: the backend accepted the task but the result did
	// not arrive within the polling window - the member may simply be slow,
	// and resubmitting the task on another member would duplicate work.
	errOCRTaskPollTimeout = errors.New("OCR task result polling timed out")
	// errMonkeyOCRNoTextualLayouts: the returned ZIP legitimately carries no
	// text layer (a pure-image input) - a property of the document, not of
	// the member.
	errMonkeyOCRNoTextualLayouts = errors.New("MonkeyOCRv2 ZIP contains no textual layouts")
	// errOCRResultNoText: the OCR backend answered successfully but with no
	// text payload (image-only or blank input) - a property of the document,
	// not of the member.
	errOCRResultNoText = errors.New("OCR result contains no text")
	// errOCRResponseTerminal: post-probe validation of a resolved target or
	// conversion of an already-received response (corrupt/empty archive,
	// rejected extraction switches) - the member answered, so these say
	// nothing that warrants flipping it.
	errOCRResponseTerminal = errors.New("OCR response handling failed terminally")
)

// ocrFailoverCanRetry excludes accepted-task polling timeouts and
// document-property failures from the flip-and-retry decision. Per-member
// timeouts (the context a relay or a parse is made under) are NOT excluded - a
// hung member must still fail over; caller cancellation on the outer context is
// handled by InvokeWithGroupFailover's ctx.Err() guard. A request the gateway
// refused itself is excluded as well: it was refused for the model, not for the
// member, and the next one would be refused the same.
func ocrFailoverCanRetry(err error) bool {
	if err == nil {
		return false
	}
	// A rejected request (payload too large, unsupported parameter, HTTP 4xx
	// other than the transient 408/429) would fail identically on any member,
	// so it must not flip one.
	if modelModule.IsRequestRejected(err) || gatewayRefused(err) {
		return false
	}
	return !errors.Is(err, errOCRTaskPollTimeout) &&
		!errors.Is(err, errMonkeyOCRNoTextualLayouts) &&
		!errors.Is(err, errOCRResultNoText) &&
		!errors.Is(err, errOCRResponseTerminal)
}

// minerUDefaultLanguage is MinerU's own OCR language default, applied when
// neither mineru_lang nor the family setup names one. It deliberately does not
// consult the knowledge base: it is an engine input, not a caption setting.
const minerUDefaultLanguage = "Chinese"

type pdfVisionPage struct {
	PageNumber int
	WidthPts   float64
	HeightPts  float64
	ImageURL   string
}

const (
	monkeyOCRv2MaxResponseBytes     = 512 << 20
	monkeyOCRv2MaxZIPMembers        = 10000
	monkeyOCRv2MaxUncompressedBytes = 2 << 30
	monkeyOCRv2DefaultTimeout       = 600 * time.Second
)

var monkeyOCRv2ImagePattern = regexp.MustCompile(`!\[([^]]*)\]\(([^)]+)\)`)

var (
	pdfVisionPromptLoader = (prompts.EmbeddedPromptLoader{}).Load
	pdfVisionPageRenderer = defaultRenderPDFVisionPages
)

// maybeDispatchPDFVision handles selected tenant PDF/OCR parsers before generic
// VLM parsing. A handled result, including an error, must not fall back to the
// ordinary PDF parser.
func maybeDispatchPDFVision(
	ctx context.Context,
	db *gorm.DB,
	fileType utility.FileType,
	filename string,
	binary []byte,
	inputs map[string]any,
	setups map[string]schema.ParserSetup,
) (parser.ParseResult, bool, error) {
	if fileType != utility.FileTypePDF {
		return parser.ParseResult{}, false, nil
	}
	setup, ok := setups["pdf"]
	if !ok {
		return parser.ParseResult{}, false, nil
	}
	if method := getStringOr(setup, "parse_method", ""); parser.HasParseMethod(utility.FileTypePDF, method) {
		// A template-pinned parser owns the whole PDF path; tenant OCR/VLM
		// backends must not intercept it.
		return parser.ParseResult{}, false, nil
	}
	tenantID := getStringOr(inputs, "tenant_id", "")
	// The tenant-selected parser and the built-in backends share one
	// normalization boundary so a future normalization fix cannot miss one
	// of the two paths. Markdown-only responses
	// are converted to JSON by NormalizeMarkdown before dispatch
	// returns, so the NormalizeResult closure below only ever applies item
	// policies to already-normalized JSON and stays idempotent.
	normalize := func(result parser.ParseResult) parser.ParseResult {
		pdf := parser.PDFParser{}
		return parser.AttachPDFOutlines(pdf.NormalizeResult(ctx, filename, result), binary)
	}
	if shouldAdaptiveChapterSplit(setup) {
		if result, handled, err := dispatchAdaptiveChapterPDF(ctx, db, filename, binary, tenantID, setup, normalize); handled {
			return result, true, err
		}
	}
	if result, handled, err := maybeDispatchTenantPDFParser(ctx, db, filename, binary, tenantID, setup); handled {
		if err != nil {
			return result, true, err
		}
		result = normalize(result)
		return result, true, result.Err
	}
	result, handled, err := dispatchPDFBackend(ctx, db, filename, binary, tenantID, setup)
	if err != nil || !handled {
		return result, handled, err
	}
	result = normalize(result)
	return result, true, result.Err
}

// dispatchPDFBackend checks whether the configured parser setup matches a dedicated
// OCR backend (such as Unlimited-OCR-2, MinerU, MonkeyOCRv2, or PaddleOCR) and routes parsing accordingly.
func dispatchPDFBackend(ctx context.Context, db *gorm.DB, filename string, binary []byte, tenantID string, setup schema.ParserSetup) (parser.ParseResult, bool, error) {
	method := getStringOr(setup, "parse_method", "")
	layout := getStringOr(setup, "layout_recognizer", "")
	layoutLower := strings.ToLower(strings.TrimSpace(layout))

	monkeySelector := layout
	if strings.TrimSpace(monkeySelector) == "" {
		monkeySelector = method
	}
	isMonkeyMatch := strings.EqualFold(strings.TrimSpace(method), "monkeyocrv2") ||
		selectorNamesParser(layoutLower, true, parserPrefix("monkeyocrv2"))
	isMonkeyByUUID := false
	if !isMonkeyMatch && tenantID != "" && strings.TrimSpace(monkeySelector) != "" && !parser.IsPDFParseMethod(monkeySelector) {
		isMonkeyByUUID = isMonkeyOCRv2LayoutModelID(ctx, db, tenantID, monkeySelector)
	}
	if isMonkeyMatch || isMonkeyByUUID {
		modelRef := ""
		if isMonkeyByUUID {
			modelRef = monkeySelector
		} else if strings.Contains(monkeySelector, "@") {
			modelRef = monkeySelector
		}
		res, err := dispatchMonkeyOCRv2PDF(ctx, db, filename, binary, tenantID, setup, modelRef)
		return res, true, err
	}

	methodLower := strings.ToLower(strings.TrimSpace(method))

	// Unlimited-OCR-2 dispatch: parse_method "unlimited-ocr-2" or "unlimited_ocr",
	// a layout_recognizer naming Unlimited-OCR-2 (either spelling, anywhere
	// in its model or provider segment), or a parse_method composite selector
	// whose provider is Unlimited-OCR-2.
	isUnlimitedOCRMatch := methodLower == "unlimited-ocr-2" || methodLower == "unlimited-ocr" || methodLower == "unlimited_ocr" ||
		selectorNamesParser(methodLower, false, parserPrefix("unlimited-ocr")) ||
		selectorNamesParser(layoutLower, true, func(segment string) bool {
			return strings.Contains(strings.ReplaceAll(segment, "_", "-"), "unlimited-ocr")
		})
	unlimitedOCRSelector := layout
	if strings.TrimSpace(unlimitedOCRSelector) == "" {
		unlimitedOCRSelector = method
	}
	isUnlimitedOCRByUUID := false
	if !isUnlimitedOCRMatch && tenantID != "" && strings.TrimSpace(unlimitedOCRSelector) != "" &&
		!parser.IsPDFParseMethod(unlimitedOCRSelector) {
		isUnlimitedOCRByUUID = isUnlimitedOCRLayoutModelID(ctx, db, tenantID, unlimitedOCRSelector)
	}
	if isUnlimitedOCRMatch || isUnlimitedOCRByUUID {
		common.Info("pdf vision dispatch: Unlimited-OCR-2 branch matched",
			zap.String("parse_method", method),
			zap.String("layout_recognizer", layout),
			zap.String("tenant_id", tenantID))
		dispatchModelID := ""
		if isUnlimitedOCRByUUID || strings.Contains(unlimitedOCRSelector, "@") {
			dispatchModelID = unlimitedOCRSelector
		}
		res, err := dispatchUnlimitedOCR2PDF(ctx, db, filename, binary, tenantID, setup, dispatchModelID)
		if err != nil {
			return parser.ParseResult{}, true, err
		}
		return res, true, nil
	}

	// MinerU dispatch: parse_method "mineru", a layout_recognizer naming
	// MinerU (in its model or provider segment), a parse_method composite
	// selector whose provider is MinerU, or a bare tenant model UUID (in
	// either field) that resolves to a MinerU OCR model.
	isMinerUMatch := methodLower == "mineru" ||
		selectorNamesParser(methodLower, false, parserPrefix("mineru")) ||
		selectorNamesParser(layoutLower, true, parserPrefix("mineru"))
	minerUSelector := layout
	if strings.TrimSpace(minerUSelector) == "" {
		minerUSelector = method
	}
	isMinerUByUUID := false
	if !isMinerUMatch && strings.TrimSpace(minerUSelector) != "" &&
		!parser.IsPDFParseMethod(minerUSelector) {
		isMinerUByUUID = isMinerULayoutModelID(ctx, db, tenantID, minerUSelector)
	}
	if isMinerUMatch || isMinerUByUUID {
		common.Info("pdf vision dispatch: MinerU branch matched",
			zap.String("parse_method", method),
			zap.String("layout_recognizer", layout),
			zap.String("tenant_id", tenantID))
		if tenantID == "" {
			return parser.ParseResult{}, true,
				fmt.Errorf("parser: MinerU requires tenant_id")
		}
		dispatchModelID := ""
		if isMinerUByUUID || strings.Contains(minerUSelector, "@") {
			dispatchModelID = minerUSelector
		}
		res, err := dispatchMinerUPDF(ctx, db, filename, binary, tenantID, setup, dispatchModelID)
		if err != nil {
			return parser.ParseResult{}, true, err
		}
		return res, true, nil
	}

	// MonkeyOCR dispatch: parse_method "monkeyocr", a layout_recognizer or
	// parse_method naming MonkeyOCR (including model@instance@provider), or a
	// bare tenant model UUID that resolves to a MonkeyOCR OCR model.
	monkeyOCRSelector := layout
	if strings.TrimSpace(monkeyOCRSelector) == "" {
		monkeyOCRSelector = method
	}
	isMonkeyOCRMatch := isMonkeyOCRPDFSelector(method, layoutLower)
	isMonkeyOCRByUUID := false
	if !isMonkeyOCRMatch && strings.TrimSpace(monkeyOCRSelector) != "" &&
		!parser.IsPDFParseMethod(monkeyOCRSelector) {
		isMonkeyOCRByUUID = isMonkeyOCRLayoutModelID(ctx, db, tenantID, monkeyOCRSelector)
	}
	if isMonkeyOCRMatch || isMonkeyOCRByUUID {
		common.Info("pdf vision dispatch: MonkeyOCR branch matched",
			zap.String("parse_method", method),
			zap.String("layout_recognizer", layout),
			zap.String("tenant_id", tenantID))
		if tenantID == "" {
			return parser.ParseResult{}, true, fmt.Errorf("parser: MonkeyOCR requires tenant_id")
		}
		dispatchModelID := ""
		if isMonkeyOCRByUUID || strings.Contains(monkeyOCRSelector, "@") {
			dispatchModelID = monkeyOCRSelector
		}
		res, err := dispatchMonkeyOCRPDF(ctx, db, filename, binary, tenantID, setup, dispatchModelID)
		return res, true, err
	}

	// PaddleOCR dispatch: parse_method "paddleocr", a layout_recognizer naming
	// PaddleOCR in its model or provider segment, or a bare tenant model UUID
	// (in either parse_method or layout_recognizer) that resolves to a
	// PaddleOCR OCR model. A bare UUID carries no provider
	// spelling in the string, so it is resolved first - mirroring
	// get_composite_model_name_by_id + normalize_layout_recognizer chain,
	// which converts the raw model UUID into model@instance@provider before
	// choosing the dispatch path.
	isPaddleOCRMatch := methodLower == "paddleocr" ||
		selectorNamesParser(layoutLower, true, parserPrefix("paddleocr"))
	// The UUID may be placed in either parse_method or layout_recognizer;
	// probe the non-empty one (layout takes precedence, then parse_method).
	// The selector is used only for the UUID probe: a string-matched
	// "paddleocr"/"@paddleocr" selector is a method name, not a model UUID,
	// so it must never reach the model resolver. Named parse methods (e.g.
	// "deepdoc") are likewise never probed as model UUIDs.
	paddleOCRSelector := layout
	if strings.TrimSpace(paddleOCRSelector) == "" {
		paddleOCRSelector = method
	}
	isPaddleOCRByUUID := false
	if !isPaddleOCRMatch && strings.TrimSpace(paddleOCRSelector) != "" &&
		!parser.IsPDFParseMethod(paddleOCRSelector) {
		isPaddleOCRByUUID = isPaddleOCRLayoutModelID(ctx, db, tenantID, paddleOCRSelector)
	}
	if isPaddleOCRMatch || isPaddleOCRByUUID {
		if tenantID == "" {
			return parser.ParseResult{}, true,
				fmt.Errorf("parser: PaddleOCR requires tenant_id")
		}
		// Only a resolved UUID may be passed to the model resolver; a string
		// match keeps the empty modelID so the tenant's PaddleOCR model is
		// resolved by provider instead.
		dispatchModelID := ""
		if isPaddleOCRByUUID {
			dispatchModelID = paddleOCRSelector
		}
		res, err := dispatchPaddleOCRPdf(ctx, db, filename, binary, tenantID, setup, dispatchModelID)
		if err != nil {
			return parser.ParseResult{}, true, err
		}
		return res, true, nil
	}

	// SoMark dispatch: parse_method "somark", a layout_recognizer naming
	// SoMark in its model or provider segment, or a bare tenant model UUID
	// (in either parse_method or layout_recognizer) that resolves to a
	// SoMark OCR model. A resolved tenant instance overrides the
	// parser's setup/env SoMark configuration with the instance's base URL
	// and API key and runs the same SoMark parser path; when the tenant has
	// no SoMark instance the branch falls through so the setup/env-driven
	// parser path (SOMARK_BASE_URL et al.) keeps working unchanged.
	isSoMarkMatch := methodLower == "somark" ||
		selectorNamesParser(layoutLower, true, parserPrefix("somark"))
	soMarkSelector := layout
	if strings.TrimSpace(soMarkSelector) == "" {
		soMarkSelector = method
	}
	isSoMarkByUUID := false
	if !isSoMarkMatch && tenantID != "" && strings.TrimSpace(soMarkSelector) != "" &&
		!parser.IsPDFParseMethod(soMarkSelector) {
		isSoMarkByUUID = isSoMarkLayoutModelID(ctx, db, tenantID, soMarkSelector)
	}
	if isSoMarkMatch || isSoMarkByUUID {
		if tenantID != "" {
			dispatchModelID := ""
			if isSoMarkByUUID || strings.Contains(soMarkSelector, "@") {
				dispatchModelID = soMarkSelector
			}
			if res, handled, err := dispatchSoMarkPDF(ctx, db, filename, binary, tenantID, setup, dispatchModelID); handled {
				return res, true, err
			}
		}
		// No tenant SoMark instance: fall through to the setup/env-driven
		// parser path.
	}

	modelID, useVision := resolvePDFVisionModelID(setup)
	if !useVision {
		return parser.ParseResult{}, false, nil
	}
	// A MiniCPM-OCR model is OCR-only and cannot serve the image2text VLM path
	// below, so its selector goes to its own parser instead.
	if isMiniCPMOCRModelSelector(ctx, db, tenantID, modelID) {
		res, err := dispatchMiniCPMOCRPDF(ctx, db, filename, binary, tenantID, modelID)
		if err != nil {
			return parser.ParseResult{}, true, err
		}
		return res, true, nil
	}
	// A Nace NDI model is OCR-only as well. NDI parses only the configured
	// pages, so they are passed on.
	if isNaceOCRModelSelector(ctx, db, tenantID, modelID) {
		pages, err := utility.NormalizePDFPages(setup["pages"])
		if err != nil {
			return parser.ParseResult{}, true, fmt.Errorf("parser: Nace pages: %w", err)
		}
		res, err := dispatchNaceOCRPDF(ctx, db, filename, binary, tenantID, modelID, pages)
		if err != nil {
			return parser.ParseResult{}, true, err
		}
		return res, true, nil
	}
	if isMistralOCRModelSelector(ctx, db, tenantID, modelID) {
		pages, err := utility.NormalizePDFPages(setup["pages"])
		if err != nil {
			return parser.ParseResult{}, true, fmt.Errorf("parser: Mistral OCR pages: %w", err)
		}
		res, err := dispatchOCRModelPDF(ctx, db, filename, binary, tenantID, modelID,
			"Mistral OCR", "mistral", &modelModule.OCRConfig{Pages: pages})
		return res, true, err
	}
	if tenantID == "" {
		return parser.ParseResult{}, true, fmt.Errorf(
			`parser: pdf parse_method %q requires tenant_id to resolve VLM model`, modelID)
	}
	pages, err := utility.NormalizePDFPages(setup["pages"])
	if err != nil {
		return parser.ParseResult{}, true, fmt.Errorf("parser: pdf vision pages: %w", err)
	}
	res, err := dispatchPDFVision(ctx, db, filename, binary, tenantID, modelID, pages)
	if err != nil {
		return parser.ParseResult{}, true, err
	}
	return res, true, nil
}

func dispatchMonkeyOCRv2PDF(ctx context.Context, db *gorm.DB, filename string, binary []byte, tenantID string, setup schema.ParserSetup, modelRef string) (parser.ParseResult, error) {
	// Group failover: resolution and endpoint setup run once per attempt and
	// their errors are terminal; only the parse-request invocation failure
	// flips a gp- reference's current member inactive and replays once.
	type monkeyOCRv2Target struct {
		// driver sends the document through the gateway, for the team's model.
		driver *client.Driver
		// fallback is the same service where the parser setup or the
		// deployment says it runs. The service needs no credential, so that is
		// where the document goes when the team's model has no address of its
		// own, as a local service's often has not.
		fallback *client.Driver
		timeout  time.Duration
		// modelID: the model (a gp- member when modelRef is a gp- group) the
		// target resolved from; the flip retires exactly it.
		modelID string
		// fromGroup: the document was sent for a resolved gp- group member.
		// Where no member resolved the request never reaches a member, so
		// none may be flipped.
		fromGroup bool
	}
	address := strings.TrimRight(getStringOr(setup, "monkeyocrv2_server_url", os.Getenv(common.EnvMonkeyOCRv2ServerURL)), "/")
	resolveTarget := func(ctx context.Context) (*monkeyOCRv2Target, error) {
		target := &monkeyOCRv2Target{timeout: monkeyOCRv2RequestTimeout(setup, nil)}
		resolved := false
		if tenantID != "" {
			driver, err := ocrDriverOf(ctx, tenantID, modelRef, "MonkeyOCRv2")
			if err == nil {
				if !strings.EqualFold(driver.Name(), "monkeyocrv2") {
					return nil, fmt.Errorf("parser: MonkeyOCRv2 requires a MonkeyOCRv2 OCR model; found %q", driver.Name())
				}
				if options := driver.Resolution().Options; len(options) > 0 {
					target.timeout = monkeyOCRv2RequestTimeout(setup, options)
				}
				target.driver, target.modelID, resolved = driver, gatewayModelOf(driver).modelID, true
			} else if address == "" {
				return nil, fmt.Errorf("parser: MonkeyOCRv2 model: %w", err)
			}
		}
		if address != "" {
			fallback, err := inlineDriver(ctx, tenantID, "MonkeyOCRv2", "MonkeyOCRv2-Parsing", address)
			if err != nil {
				return nil, fmt.Errorf("parser: MonkeyOCRv2 model: %w", err)
			}
			target.fallback = fallback
			if target.driver == nil {
				target.driver = fallback
			}
		}
		if target.driver == nil {
			return nil, fmt.Errorf("parser: MonkeyOCRv2 requires monkeyocrv2_server_url or MONKEYOCRV2_SERVER_URL")
		}
		_, refIsGroup := common.ParseGroupModelRef(modelRef)
		target.fromGroup = refIsGroup && resolved
		return target, nil
	}

	var result parser.ParseResult
	var attemptTarget *monkeyOCRv2Target
	// Only flip while the failed invocation actually targeted the resolved
	// group member; a fallback to the setup/environment URL says nothing
	// about any member's health.
	failoverCanRetry := func(err error) bool {
		return attemptTarget != nil && attemptTarget.fromGroup && ocrFailoverCanRetry(err)
	}
	err := dao.InvokeWithGroupFailover(ctx, db, tenantID, entity.ModelTypeOCR, modelRef,
		func(ctx context.Context) (*monkeyOCRv2Target, error) {
			attemptTarget = nil
			target, rerr := resolveTarget(ctx)
			if rerr == nil {
				attemptTarget = target
			}
			return target, rerr
		}, nil,
		func(ctx context.Context, target *monkeyOCRv2Target) error {
			ctx, cancel := context.WithTimeout(ctx, target.timeout)
			defer cancel()
			zipBytes, invErr := monkeyOCRv2Parse(ctx, target.driver, filename, binary)
			if errors.Is(invErr, client.ErrNoEndpoint) && target.fallback != nil {
				common.WarnCtx(ctx, "pdf vision dispatch: the team's MonkeyOCRv2 model has no address of its own, sending the document where the parser setup says",
					zap.String("tenant_id", tenantID))
				zipBytes, invErr = monkeyOCRv2Parse(ctx, target.fallback, filename, binary)
			}
			if invErr != nil {
				return invErr
			}
			budget := media.NewBudget()
			res, invErr := monkeyOCRv2ParseArchive(ctx, filename, zipBytes, budget)
			if invErr != nil {
				return invErr
			}
			res.Warnings = append(res.Warnings, budget.Warnings()...)
			result = res
			return nil
		}, func(t *monkeyOCRv2Target) string { return t.modelID }, failoverCanRetry)
	if err != nil {
		return parser.ParseResult{}, err
	}
	return result, result.Err
}

// normalizePDFMarkdown converts a PDF backend Markdown response (MonkeyOCRv2,
// MinerU V1 fallback) into the structured JSON contract via the parser
// package's NormalizeMarkdown. This keeps the markdown→JSON boundary in the
// parser package, matching the NormalizeResult path used for JSON backends, and
// lets the downstream NormalizeResult closure stay idempotent for JSON.
func normalizePDFMarkdown(ctx context.Context, filename, md string) parser.ParseResult {
	return (&parser.PDFParser{}).NormalizeMarkdown(ctx, filename, md)
}

// isMonkeyOCRv2LayoutModelID reports whether a bare tenant model UUID, with no
// composite hint, resolves to an active OCR model driven by MonkeyOCRv2.
func isMonkeyOCRv2LayoutModelID(ctx context.Context, db *gorm.DB, tenantID, modelID string) bool {
	if db == nil || strings.TrimSpace(modelID) == "" {
		return false
	}
	return ocrDriverIs(ctx, tenantID, modelID, "monkeyocrv2")
}

// isUnlimitedOCRDriverName reports whether a provider's driver is an
// Unlimited-OCR-2 one.
func isUnlimitedOCRDriverName(name string) bool {
	name = strings.ToLower(strings.TrimSpace(name))
	return name == "unlimited_ocr" || strings.Contains(name, "unlimited")
}

// isUnlimitedOCRLayoutModelID reports whether a model ID resolves to an
// Unlimited-OCR model.
func isUnlimitedOCRLayoutModelID(ctx context.Context, db *gorm.DB, tenantID, modelID string) bool {
	if db == nil || strings.TrimSpace(modelID) == "" {
		return false
	}
	driver, err := gatewayDriver(ctx, tenantID, entity.ModelTypeOCR, modelID)
	return err == nil && isUnlimitedOCRDriverName(driver.Name())
}

// dispatchUnlimitedOCR2PDF routes PDF parsing to the Unlimited-OCR-2 inference engine.
func dispatchUnlimitedOCR2PDF(
	ctx context.Context,
	db *gorm.DB,
	filename string,
	binary []byte,
	tenantID string,
	setup schema.ParserSetup,
	modelRef string,
) (parser.ParseResult, error) {
	environmentURL := strings.TrimRight(os.Getenv(common.EnvUnlimitedOCRServerURL), "/")
	if environmentURL == "" {
		environmentURL = strings.TrimRight(os.Getenv(common.EnvUnlimitedOCRAPIServer), "/")
	}
	// Group failover: resolution and driver/config setup run once per attempt
	// and their errors are terminal; only the submit/poll invocation failure
	// flips a gp- reference's current member inactive and replays once.
	type unlimitedOCRTarget struct {
		// driver sends the requests through the gateway: for the team's model,
		// or for the service where the parser setup, the deployment or its own
		// default says it runs, which needs no credential, where the team has
		// no model for it.
		driver      *client.Driver
		parseConfig *modelModule.ParseFileConfig
		timeout     time.Duration
		// modelID: the model (a gp- member when modelRef is a gp- group) the
		// target resolved from; empty where none did, in which case no member
		// is invoked and none may be flipped.
		modelID string
	}
	resolveTarget := func(ctx context.Context) (*unlimitedOCRTarget, error) {
		target := &unlimitedOCRTarget{}
		if tenantID != "" {
			driver, err := ocrDriverOf(ctx, tenantID, modelRef, "Unlimited-OCR-2")
			if err != nil {
				if modelRef != "" || (environmentURL == "" && getStringOr(setup, "unlimited_ocr_server_url", "") == "") {
					return nil, fmt.Errorf("parser: Unlimited-OCR-2 model: %w", err)
				}
				common.WarnCtx(ctx, "pdf vision dispatch: Unlimited-OCR-2 model resolution failed, falling back to environment/setup URL",
					zap.String("tenant_id", tenantID))
			} else {
				if !isUnlimitedOCRDriverName(driver.Name()) {
					return nil, fmt.Errorf(
						"parser: Unlimited-OCR-2 requires an Unlimited-OCR-2 OCR model; found %q", driver.Name())
				}
				target.driver, target.modelID = driver, gatewayModelOf(driver).modelID
				target.timeout = unlimitedOCR2RequestTimeout(setup, driver.Resolution().Options)
			}
		}
		if target.driver == nil {
			// Recomputed per attempt: a group-failover retry re-runs this, and
			// the address is the setup's or the deployment's own, never one a
			// failed member was reached at.
			address := strings.TrimRight(getStringOr(setup, "unlimited_ocr_server_url", environmentURL), "/")
			if address == "" {
				address = unlimitedOCRDefaultAddress
			}
			driver, err := inlineDriver(ctx, tenantID, "Unlimited-OCR-2", "Unlimited-OCR-2", address)
			if err != nil {
				return nil, fmt.Errorf("parser: Unlimited-OCR-2 model: %w", err)
			}
			target.driver, target.timeout = driver, unlimitedOCR2RequestTimeout(setup, nil)
		}

		cropMode := getStringOr(setup, "unlimited_ocr_crop_mode", "auto")
		noRepeatNgram := getIntOr(setup, "unlimited_ocr_no_repeat_ngram_size", 35)
		pageGuard := getBoolOr(setup, "unlimited_ocr_page_guard", true)

		target.parseConfig = &modelModule.ParseFileConfig{
			CropMode:          cropMode,
			NoRepeatNgramSize: noRepeatNgram,
			PageGuard:         &pageGuard,
		}
		return target, nil
	}
	var result parser.ParseResult
	err := dao.InvokeWithGroupFailover(ctx, db, tenantID, entity.ModelTypeOCR, modelRef,
		resolveTarget, nil,
		func(ctx context.Context, target *unlimitedOCRTarget) error {
			taskID, invErr := submitUnlimitedOCRTask(ctx, target.driver, binary, target.parseConfig)
			if errors.Is(invErr, client.ErrNoEndpoint) {
				// The team's model was saved with no address of its own, and the
				// deployment names none for it. The parser setup's address is not
				// used in its place: it is the caller's, and the model's
				// credential would be sent there.
				return fmt.Errorf("parser: Unlimited-OCR-2 model requires a server URL on the model or %s (%w)",
					common.EnvUnlimitedOCRServerURL, invErr)
			}
			if invErr != nil {
				return fmt.Errorf("parser: Unlimited-OCR-2 submit: %w", invErr)
			}
			taskResult, invErr := pollUnlimitedOCRTaskResult(ctx, target.driver, taskID, target.timeout)
			if invErr != nil {
				return fmt.Errorf("parser: Unlimited-OCR-2 result: %w", invErr)
			}

			if strings.TrimSpace(taskResult.Markdown) != "" {
				res := normalizePDFMarkdown(ctx, filename, taskResult.Markdown)
				if res.File == nil {
					res.File = map[string]any{}
				}
				res.File["name"] = filename
				res.File["parse_method"] = "unlimited_ocr"
				if len(taskResult.ContentList) > 0 {
					sizes, _ := mineruPageSizes(ctx, binary)
					res = unlimitedOCRAttachPositions(res, taskResult.ContentList, sizes)
					pageCount := unlimitedOCRContentListPageCount(taskResult.ContentList)
					if pageCount > 0 {
						res.File["page_count"] = pageCount
					}
				}
				result = res
				return nil
			}

			if len(taskResult.ContentList) > 0 {
				sizes, _ := mineruPageSizes(ctx, binary)
				items := make([]map[string]any, 0, len(taskResult.ContentList))
				for _, rawItem := range taskResult.ContentList {
					if converted := mineruContentItemToJSON(rawItem, nil, sizes); converted != nil {
						items = append(items, converted)
					}
				}
				if len(items) > 0 {
					result = parser.ParseResult{
						File: map[string]any{
							"name":         filename,
							"page_count":   mineruItemPageCount(items),
							"outline":      []map[string]any{},
							"parse_method": "unlimited_ocr",
						},
						JSON: parser.MapsToItems(items),
					}
					return nil
				}
			}

			result = normalizePDFMarkdown(ctx, filename, taskResult.Markdown)
			return nil
		}, func(t *unlimitedOCRTarget) string { return t.modelID }, ocrFailoverCanRetry)
	if err != nil {
		return parser.ParseResult{}, err
	}
	return result, nil
}

// unlimitedOCRDefaultAddress is where Unlimited-OCR-2 is asked where neither
// the parser setup, the deployment nor a model of the team names its address.
const unlimitedOCRDefaultAddress = "http://host.docker.internal:18000"

// submitUnlimitedOCRTask hands a document to Unlimited-OCR-2, through the
// gateway, and reads the task it was given.
func submitUnlimitedOCRTask(ctx context.Context, driver *client.Driver, binary []byte, config *modelModule.ParseFileConfig) (string, error) {
	form, contentType, err := modelModule.UnlimitedOCRParseForm(binary, "pipeline", config)
	if err != nil {
		return "", err
	}
	status, answer, err := relayDocument(ctx, driver, http.MethodPost, "file_parse", contentType, form)
	if err != nil {
		return "", fmt.Errorf("failed to send parse request: %w", err)
	}
	if status != http.StatusOK && status != http.StatusAccepted {
		return "", fmt.Errorf("Unlimited-OCR-2 API failed with status %d: %s", status, providerErrorText(answer))
	}
	return modelModule.UnlimitedOCRTaskIDOf(answer)
}

// pollUnlimitedOCRTaskResult queries task status periodically until Markdown and/or content_list is ready.
func pollUnlimitedOCRTaskResult(ctx context.Context, driver *client.Driver, taskID string, timeout time.Duration) (*modelModule.UnlimitedOCRTaskResult, error) {
	deadline := time.Now().Add(timeout)
	var lastErr error
	for {
		res, err := unlimitedOCRTaskResult(ctx, driver, taskID)
		if err == nil {
			if strings.TrimSpace(res.Markdown) != "" || len(res.ContentList) > 0 {
				return res, nil
			}
		} else {
			if errors.Is(err, modelModule.ErrTaskAuthorization) {
				return nil, fmt.Errorf("Unlimited-OCR-2 task %s result: %w", taskID, err)
			}
			lastErr = err
		}
		if time.Now().After(deadline) {
			// Mark as a polling timeout: the backend accepted the task and may
			// simply be slow, so failover must not flip the member or
			// resubmit the task on another member.
			if lastErr != nil {
				return nil, fmt.Errorf("timed out waiting for Unlimited-OCR-2 task %s: last error: %w (%w)", taskID, lastErr, errOCRTaskPollTimeout)
			}
			return nil, fmt.Errorf("timed out waiting for Unlimited-OCR-2 task %s (%w)", taskID, errOCRTaskPollTimeout)
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(2 * time.Second):
		}
	}
}

// unlimitedOCRTaskResult is what Unlimited-OCR-2 says of a task so far, asked
// through the gateway as a poll of the request that gave it the task. Its
// refusal to say, by the credential it was not given, is the task's; any other
// failure is one the next poll may not have.
func unlimitedOCRTaskResult(ctx context.Context, driver *client.Driver, taskID string) (*modelModule.UnlimitedOCRTaskResult, error) {
	status, answer, err := relayPoll(ctx, driver, http.MethodGet, "tasks/"+taskID+"/result")
	if err != nil {
		return nil, fmt.Errorf("failed to send status request: %w", err)
	}
	if status != http.StatusOK && status != http.StatusAccepted {
		if status == http.StatusUnauthorized || status == http.StatusForbidden {
			return nil, fmt.Errorf("%w: Unlimited-OCR-2 status API failed with status %d: %s",
				modelModule.ErrTaskAuthorization, status, providerErrorText(answer))
		}
		return nil, fmt.Errorf("Unlimited-OCR-2 status API failed with status %d: %s", status, providerErrorText(answer))
	}
	return modelModule.UnlimitedOCRTaskResultOf(answer)
}

// unlimitedOCR2RequestTimeout resolves the polling timeout for Unlimited-OCR-2,
// checking setup parameters, the model's saved settings, and environment variables.
func unlimitedOCR2RequestTimeout(setup schema.ParserSetup, options map[string]string) time.Duration {
	value := ""
	if raw, ok := setup["unlimited_ocr_timeout"]; ok {
		value = strings.TrimSpace(fmt.Sprint(raw))
	}
	if value == "" {
		value = options["unlimited_ocr_timeout"]
	}
	if value == "" {
		value = os.Getenv(common.EnvUnlimitedOCRTimeout)
	}
	seconds, err := strconv.Atoi(value)
	if err != nil || seconds <= 0 {
		return 30 * time.Minute
	}
	return time.Duration(seconds) * time.Second
}

func stringAny(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	if v == nil {
		return ""
	}
	return fmt.Sprint(v)
}

func unlimitedOCRNormalizeText(text string) string {
	return strings.Join(strings.Fields(text), " ")
}

var unlimitedOCRMarkdownPrefix = regexp.MustCompile(`^(#{1,6}\s+|[-*]\s+|\d+\.\s+)`)

func unlimitedOCRStripMarkdownPrefix(text string) (string, bool) {
	stripped := unlimitedOCRMarkdownPrefix.ReplaceAllString(text, "")
	return stripped, stripped != text
}

func extractHeadingLevel(text string) int {
	trimmed := strings.TrimSpace(text)
	level := 0
	for level < len(trimmed) && trimmed[level] == '#' {
		level++
	}
	if level > 0 && level <= 6 && (level == len(trimmed) || trimmed[level] == ' ') {
		return level
	}
	return 0
}

func unlimitedOCRContentListPageCount(contentList []map[string]any) int {
	maxPage := 0
	for _, item := range contentList {
		if pageIdx, ok := mineruJSONInt(item["page_idx"]); ok && pageIdx >= 0 {
			if page := pageIdx + 1; page > maxPage {
				maxPage = page
			}
		}
	}
	return maxPage
}

type unlimitedOCRTextMatch struct {
	pageNo    int
	positions [][]any
	level     int
}

type unlimitedOCRTableGroup struct {
	firstPage int
	positions [][]any
}

func unlimitedOCRAttachPositions(res parser.ParseResult, contentList []map[string]any, pageSizes map[int][2]float64) parser.ParseResult {
	if res.Err != nil || len(res.JSON) == 0 || len(contentList) == 0 {
		return res
	}

	textMatches := map[string][]unlimitedOCRTextMatch{}
	var tableGroups []unlimitedOCRTableGroup
	var curTableGroup *unlimitedOCRTableGroup

	for _, item := range contentList {
		typ := strings.ToLower(strings.TrimSpace(stringAny(item["type"])))
		pageIdx, _ := mineruJSONInt(item["page_idx"])
		pageNo := pageIdx + 1
		pos := mineruItemPositions(item, pageSizes)

		isTable := typ == "table" || typ == "cross_table" || typ == "append_table"
		if isTable {
			if curTableGroup == nil || typ == "table" {
				tableGroups = append(tableGroups, unlimitedOCRTableGroup{firstPage: pageNo})
				curTableGroup = &tableGroups[len(tableGroups)-1]
			}
			if curTableGroup.firstPage == 0 {
				curTableGroup.firstPage = pageNo
			}
			if len(pos) > 0 {
				curTableGroup.positions = append(curTableGroup.positions, pos...)
			}
			continue
		}

		curTableGroup = nil

		text := unlimitedOCRNormalizeText(stringAny(item["text"]))
		if text == "" {
			continue
		}
		level := 0
		if typ == "title" {
			if lvl, ok := mineruJSONInt(item["level"]); ok && lvl > 0 {
				level = lvl
			} else if lvl, ok := mineruJSONInt(item["heading_level"]); ok && lvl > 0 {
				level = lvl
			} else {
				level = extractHeadingLevel(stringAny(item["text"]))
			}
		}

		m := unlimitedOCRTextMatch{
			pageNo:    pageNo,
			positions: pos,
			level:     level,
		}
		textMatches[text] = append(textMatches[text], m)
		if stripped, changed := unlimitedOCRStripMarkdownPrefix(text); changed && stripped != "" {
			textMatches[stripped] = append(textMatches[stripped], m)
		}
	}

	numTablesInJSON := 0
	for _, it := range res.JSON {
		m := it.ToMap()
		if m["doc_type_kwd"] == "table" || m["layout"] == "table" {
			numTablesInJSON++
		}
	}
	if numTablesInJSON == 1 && len(tableGroups) > 1 {
		var combinedPos [][]any
		firstPage := tableGroups[0].firstPage
		for _, tg := range tableGroups {
			combinedPos = append(combinedPos, tg.positions...)
			if firstPage == 0 || (tg.firstPage > 0 && tg.firstPage < firstPage) {
				firstPage = tg.firstPage
			}
		}
		tableGroups = []unlimitedOCRTableGroup{{firstPage: firstPage, positions: combinedPos}}
	}

	itemMaps := make([]map[string]any, len(res.JSON))
	usedText := map[string]int{}
	tableIdx := 0

	for i, item := range res.JSON {
		m := maps.Clone(item.ToMap())
		layout, _ := m["layout"].(string)
		docType, _ := m["doc_type_kwd"].(string)

		if docType == "table" || layout == "table" {
			if tableIdx < len(tableGroups) {
				tg := tableGroups[tableIdx]
				tableIdx++
				if tg.firstPage > 0 {
					m["page_number"] = tg.firstPage
				}
				if len(tg.positions) > 0 {
					m["positions"] = tg.positions
					m["_pdf_positions"] = tg.positions
				}
			}
			itemMaps[i] = m
			continue
		}

		rawText := stringAny(m["text"])
		norm := unlimitedOCRNormalizeText(rawText)
		stripped, _ := unlimitedOCRStripMarkdownPrefix(norm)

		isHeading := layout == "heading" || layout == "title"
		var match *unlimitedOCRTextMatch

		for _, key := range []string{stripped, norm} {
			if key == "" {
				continue
			}
			if matches, ok := textMatches[key]; ok {
				idx := usedText[key]
				if idx < len(matches) {
					match = &matches[idx]
					usedText[key]++
					break
				}
			}
		}

		if match != nil {
			if match.pageNo > 0 {
				m["page_number"] = match.pageNo
			}
			if len(match.positions) > 0 {
				m["positions"] = match.positions
				m["_pdf_positions"] = match.positions
			}
			if isHeading && m["heading_level"] == nil && match.level > 0 {
				m["heading_level"] = match.level
			}
		}

		if isHeading {
			if m["heading_level"] == nil {
				if lvl := extractHeadingLevel(rawText); lvl > 0 {
					m["heading_level"] = lvl
				} else {
					m["heading_level"] = 1
				}
			}
		}

		itemMaps[i] = m
	}

	res.JSON = parser.MapsToItems(itemMaps)
	return res
}

// getIntOr safely extracts an integer from a parameter map with a fallback default.
func getIntOr(m map[string]any, key string, def int) int {
	if m == nil {
		return def
	}
	v, ok := m[key]
	if !ok || v == nil {
		return def
	}
	switch val := v.(type) {
	case int:
		return val
	case int64:
		return int(val)
	case float64:
		return int(val)
	case string:
		if i, err := strconv.Atoi(strings.TrimSpace(val)); err == nil {
			return i
		}
	}
	return def
}

// getBoolOr safely extracts a boolean from a parameter map with a fallback default.
func getBoolOr(m map[string]any, key string, def bool) bool {
	if m == nil {
		return def
	}
	v, ok := m[key]
	if !ok || v == nil {
		return def
	}
	switch val := v.(type) {
	case bool:
		return val
	case string:
		if b, err := strconv.ParseBool(strings.TrimSpace(val)); err == nil {
			return b
		}
	}
	return def
}

// monkeyOCRv2Parse sends a document to a MonkeyOCRv2 service's /parse through
// the gateway and reads the archive it answers with.
func monkeyOCRv2Parse(ctx context.Context, driver *client.Driver, filename string, binary []byte) ([]byte, error) {
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	part, err := writer.CreateFormFile("files", filepath.Base(filename))
	if err != nil {
		return nil, err
	}
	if _, err = part.Write(binary); err != nil {
		return nil, err
	}
	_ = writer.WriteField("start_page_id", "0")
	_ = writer.WriteField("end_page_id", "99999")
	if err = writer.Close(); err != nil {
		return nil, err
	}
	finish := agentruntime.TrackIO(ctx, "Parser", "remote parser", "backend=MonkeyOCRv2")
	status, data, err := relayDocument(ctx, driver, http.MethodPost, "parse", writer.FormDataContentType(), body.Bytes())
	finish()
	if err != nil {
		return nil, fmt.Errorf("MonkeyOCRv2 request: %w", err)
	}
	if len(data) > monkeyOCRv2MaxResponseBytes {
		return nil, fmt.Errorf("MonkeyOCRv2 response exceeds %d bytes", monkeyOCRv2MaxResponseBytes)
	}
	if status != http.StatusOK {
		return nil, fmt.Errorf("MonkeyOCRv2 HTTP %d: %s", status, string(data))
	}
	return data, nil
}

// monkeyOCRv2RequestTimeout resolves the MonkeyOCRv2 parse timeout with
// precedence: the parser setup, then the model's own settings (the
// monkeyocrv2_timeout its instance saved, under either spelling), then the
// MONKEYOCRV2_TIMEOUT environment variable.
func monkeyOCRv2RequestTimeout(setup schema.ParserSetup, options map[string]string) time.Duration {
	value := ""
	if raw, ok := setup["monkeyocrv2_timeout"]; ok {
		value = strings.TrimSpace(fmt.Sprint(raw))
	}
	if value == "" && options != nil {
		value = strings.TrimSpace(options["monkeyocrv2_timeout"])
	}
	if value == "" {
		value = os.Getenv(common.EnvMonkeyOCRv2Timeout)
	}
	seconds, err := strconv.Atoi(value)
	if err != nil || seconds <= 0 {
		return monkeyOCRv2DefaultTimeout
	}
	return time.Duration(seconds) * time.Second
}

func monkeyOCRv2ParseArchive(ctx context.Context, filename string, zipBytes []byte, budget *media.Budget) (parser.ParseResult, error) {
	reader, err := zip.NewReader(bytes.NewReader(zipBytes), int64(len(zipBytes)))
	if err != nil {
		return parser.ParseResult{}, fmt.Errorf("MonkeyOCRv2 returned invalid ZIP: %w", err)
	}
	if len(reader.File) > monkeyOCRv2MaxZIPMembers {
		return parser.ParseResult{}, fmt.Errorf("MonkeyOCRv2 ZIP contains too many files")
	}
	var uncompressed uint64
	for _, file := range reader.File {
		uncompressed += file.UncompressedSize64
		if uncompressed > monkeyOCRv2MaxUncompressedBytes {
			return parser.ParseResult{}, fmt.Errorf("MonkeyOCRv2 ZIP is too large after extraction")
		}
	}
	var canonicalJSON, legacyJSON, markdownFiles []*zip.File
	var documentMarkdown *zip.File
	images := make(map[string]*zip.File)
	for _, file := range reader.File {
		if strings.HasPrefix(strings.ToLower(mime.TypeByExtension(path.Ext(file.Name))), "image/") {
			images[path.Base(file.Name)] = file
		}
		cleanName := strings.TrimPrefix(path.Clean(file.Name), "./")
		parts := strings.Split(cleanName, "/")
		if strings.EqualFold(path.Ext(cleanName), ".md") {
			markdownFiles = append(markdownFiles, file)
			if len(parts) == 2 && parts[1] == parts[0]+".md" && parts[0] == strings.TrimSuffix(path.Base(filename), path.Ext(filename)) {
				documentMarkdown = file
			}
		}
		if len(parts) == 2 && parts[1] == parts[0]+".json" {
			canonicalJSON = append(canonicalJSON, file)
		}
		if strings.Contains("/"+file.Name, "/jsons/") && strings.HasSuffix(file.Name, ".json") {
			legacyJSON = append(legacyJSON, file)
		}
	}
	candidates := canonicalJSON
	if len(candidates) == 0 {
		candidates = legacyJSON
	}
	if len(candidates) == 0 {
		for _, file := range reader.File {
			if strings.HasSuffix(file.Name, "all_results.json") {
				candidates = append(candidates, file)
			}
		}
	}
	var sections []monkeyOCRv2Section
	for _, file := range candidates {
		data, err := readPDFZipFile(file)
		if err != nil {
			return parser.ParseResult{}, err
		}
		var raw any
		if err := json.Unmarshal(data, &raw); err != nil {
			return parser.ParseResult{}, fmt.Errorf("parse %s: %w", file.Name, err)
		}
		sections = append(sections, monkeyOCRv2Sections(raw, images, budget)...)
	}
	fileMeta := map[string]any{"name": filename, "parse_method": "monkeyocrv2", "outline": []map[string]any{}}
	if len(sections) == 0 {
		if len(markdownFiles) == 1 {
			documentMarkdown = markdownFiles[0]
		}
		if documentMarkdown != nil {
			data, err := readPDFZipFile(documentMarkdown)
			if err != nil {
				return parser.ParseResult{}, err
			}
			if md := strings.TrimSpace(string(data)); md != "" {
				res := normalizePDFMarkdown(ctx, filename, md)
				maps.Copy(res.File, fileMeta)
				res.Warnings = append(res.Warnings, "MonkeyOCRv2 returned Markdown without layout positions")
				return res, res.Err
			}
		}
		return parser.ParseResult{}, errMonkeyOCRNoTextualLayouts
	}
	return monkeyOCRv2LayoutResult(ctx, filename, fileMeta, sections)
}

func monkeyOCRv2LayoutResult(ctx context.Context, filename string, fileMeta map[string]any, sections []monkeyOCRv2Section) (parser.ParseResult, error) {
	res := parser.ParseResult{File: fileMeta}
	var maxPage int
	for _, section := range sections {
		if err := ctx.Err(); err != nil {
			return parser.ParseResult{}, err
		}
		maxPage = max(maxPage, section.page)
		fields := map[string]any{"text": section.text, "doc_type_kwd": "text", "layout": section.layout}
		switch section.layout {
		case "figure":
			fields["doc_type_kwd"] = "image"
			if section.image != "" {
				fields["image"] = section.image
			} else {
				fields["media_omitted"] = true
			}
		case "table":
			// A table body can itself be Markdown or HTML. Decode that body
			// in isolation so every cell and note keeps its source region.
			if strings.HasPrefix(strings.ToLower(strings.TrimSpace(section.text)), "<table") {
				fields["doc_type_kwd"] = "table"
				break
			}
			table := normalizePDFMarkdown(ctx, filename, section.text)
			if table.Err != nil {
				return parser.ParseResult{}, table.Err
			}
			res.Warnings = append(res.Warnings, table.Warnings...)
			for _, item := range table.JSON {
				fields := item.ToMap()
				if data, ok := fields["table"].(*entity.TableData); ok {
					data.Page = section.page
					fields["layout"] = "table"
				}
				res.JSON = append(res.JSON, section.item(fields))
			}
			continue
		}
		res.JSON = append(res.JSON, section.item(fields))
	}
	if maxPage > 0 {
		fileMeta["page_count"] = maxPage
	}
	res = (&parser.PDFParser{}).NormalizeResult(ctx, filename, res)
	return res, res.Err
}

type monkeyOCRv2Section struct {
	text     string
	image    string
	layout   string
	page     int
	position []any
}

func (s monkeyOCRv2Section) item(fields map[string]any) parser.DocItem {
	fields["_preserve_order"] = true
	if s.page > 0 {
		fields["page_number"] = s.page
	}
	if len(s.position) > 0 {
		rows := [][]any{s.position}
		fields["positions"], fields["_pdf_positions"] = rows, rows
	}
	return parser.DocItemFromMap(fields)
}

func monkeyOCRv2Sections(raw any, images map[string]*zip.File, budget *media.Budget) []monkeyOCRv2Section {
	if object, ok := raw.(map[string]any); ok {
		for _, key := range []string{"layouts", "content_list", "results", "items"} {
			if value, exists := object[key]; exists {
				return monkeyOCRv2Sections(value, images, budget)
			}
		}
		label := strings.ToLower(strings.ReplaceAll(getAnyString(object, "type", "label"), "_", "-"))
		switch label {
		case "page-header", "page-footer", "page-number", "discarded":
			return nil
		}
		page, position := monkeyOCRv2LayoutPosition(object)
		section := monkeyOCRv2Section{layout: monkeyOCRv2LayoutKind(label), page: page, position: position}
		for _, key := range []string{"text", "content", "markdown", "table_body"} {
			if text, ok := object[key].(string); ok && strings.TrimSpace(text) != "" {
				section.text = text
				break
			}
		}
		if section.layout == "figure" || (section.layout == "text" && strings.Contains(section.text, "![")) {
			matches := monkeyOCRv2ImagePattern.FindAllStringSubmatchIndex(section.text, -1)
			if len(matches) > 0 {
				return monkeyOCRv2ImageSections(section, matches, images, budget)
			}
		}
		if section.layout == "figure" {
			if !section.hasCropRegion() {
				return nil
			}
		} else if section.text == "" {
			return nil
		}
		return []monkeyOCRv2Section{section}
	}
	items, ok := raw.([]any)
	if !ok {
		return nil
	}
	var result []monkeyOCRv2Section
	for _, item := range items {
		result = append(result, monkeyOCRv2Sections(item, images, budget)...)
	}
	return result
}

func (s monkeyOCRv2Section) hasCropRegion() bool {
	return len(s.position) > 0 && parser.HasPDFCropRegion(map[string]any{"positions": [][]any{s.position}})
}

// Each image inherits its source layout's region. Partition the surrounding
// prose across the items so concatenating their text preserves the content
// in reading order without repeating it for each image.
func monkeyOCRv2ImageSections(section monkeyOCRv2Section, matches [][]int, images map[string]*zip.File, budget *media.Budget) []monkeyOCRv2Section {
	var result []monkeyOCRv2Section
	start := 0
	for i, match := range matches {
		alt := section.text[match[2]:match[3]]
		target := section.text[match[4]:match[5]]
		image := monkeyOCRv2EmbeddedImage(target, images, budget)
		item := section
		item.text = section.text[start:match[0]] + alt
		start = match[1]
		if i == len(matches)-1 {
			item.text += section.text[start:]
		}
		if image != "" || item.hasCropRegion() {
			item.layout, item.image = "figure", image
		} else if strings.TrimSpace(item.text) != "" {
			item.layout = "text"
		} else {
			continue
		}
		result = append(result, item)
	}
	return result
}

// monkeyOCRv2LayoutPosition turns a layout's page_num (1-based, default 1) and
// bbox [x0, y0, x1, y1] into a [page, left, right, top, bottom] row. It
// returns nil when the layout has no usable bbox.
func monkeyOCRv2LayoutPosition(object map[string]any) (int, []any) {
	page, _ := mineruJSONInt(object["page_num"])
	bbox := mineruJSONFloatSlice(object["bbox"])
	if len(bbox) != 4 {
		return max(0, page), nil
	}
	page = max(1, page)
	x0, y0, x1, y1 := bbox[0], bbox[1], bbox[2], bbox[3]
	if x0 > x1 {
		x0, x1 = x1, x0
	}
	if y0 > y1 {
		y0, y1 = y1, y0
	}
	return page, []any{page, x0, x1, y0, y1}
}

// monkeyOCRv2EmbeddedImage resolves a markdown image reference against the
// ZIP's images and returns the base64 payload for an ImageItem, charged to the
// shared embedded-media budget. When the budget omits the payload the alt
// text is kept without the image link: the chunker crops the region on
// demand from the source PDF (issue #21214).
func monkeyOCRv2EmbeddedImage(target string, images map[string]*zip.File, budget *media.Budget) string {
	target = strings.Trim(strings.TrimSpace(target), `"'`)
	if len(target) >= len("data:") && strings.EqualFold(target[:len("data:")], "data:") {
		// The service already inlined the payload: the ZIP lookup can never
		// find it. Apply the shared budget to the decoded bytes instead, so
		// a present payload is kept (or falls back to a position-only
		// carrier) instead of being silently lost.
		comma := strings.Index(target, ",")
		if comma < 0 {
			return ""
		}
		header := strings.ToLower(target[:comma])
		if !strings.HasPrefix(header, "data:image/") || !strings.HasSuffix(header, ";base64") {
			return ""
		}
		decoded, err := base64.StdEncoding.DecodeString(target[comma+1:])
		if err != nil || len(decoded) == 0 {
			return ""
		}
		if budget != nil {
			// The budget enforces the per-image and run limits, so an
			// oversized payload is omitted with a per-image warning and the
			// alt text stays as the position carrier, matching the ZIP
			// path. The direct size check below only applies when no budget
			// collects warnings.
			reservation, admission := budget.ReserveOccurrence(media.Size(len(decoded)))
			if admission != media.Admitted || !reservation.Commit(media.Size(len(decoded))) {
				return ""
			}
			return base64.StdEncoding.EncodeToString(decoded)
		}
		if len(decoded) > media.ImageMaxBytes() {
			return ""
		}
		return base64.StdEncoding.EncodeToString(decoded)
	}
	file := images[path.Base(target)]
	if file == nil {
		return ""
	}
	var reservation *media.Reservation
	if budget != nil {
		var admission media.Admission
		reservation, admission = budget.ReserveOccurrence(media.Size(file.UncompressedSize64))
		if admission != media.Admitted {
			return ""
		}
	}
	data, ok := mineruReadBounded(file, int64(media.ImageMaxBytes()))
	if !ok || (reservation != nil && !reservation.Commit(media.Size(len(data)))) {
		return ""
	}
	return base64.StdEncoding.EncodeToString(data)
}

// monkeyOCRv2LayoutKind maps a MonkeyOCRv2 layout label to the layout kind
// used downstream; unrecognized labels are ordinary text.
func monkeyOCRv2LayoutKind(label string) string {
	switch label {
	case "title", "heading", "section-header":
		return "title"
	case "list", "list-item":
		return "list"
	case "code", "caption", "footnote":
		return label
	case "formula", "equation":
		return "equation"
	case "table":
		return "table"
	case "picture", "figure", "image":
		return "figure"
	default:
		return "text"
	}
}

func getAnyString(object map[string]any, keys ...string) string {
	for _, key := range keys {
		if value, ok := object[key].(string); ok {
			return value
		}
	}
	return ""
}

type mineruExtractionOptions struct {
	formulaEnable bool
	tableEnable   bool
}

// readMinerUExtractionOptions keeps defaults and validation identical for
// component construction and dispatch. Only absence means "enabled".
func readMinerUExtractionOptions(setup schema.ParserSetup) (mineruExtractionOptions, error) {
	options := mineruExtractionOptions{formulaEnable: true, tableEnable: true}
	for _, field := range []struct {
		key   string
		value *bool
	}{
		{"mineru_formula_enable", &options.formulaEnable},
		{"mineru_table_enable", &options.tableEnable},
	} {
		if raw, exists := setup[field.key]; exists {
			value, ok := raw.(bool)
			if !ok {
				return options, fmt.Errorf("pdf.%s must be a boolean", field.key)
			}
			*field.value = value
		}
	}
	return options, nil
}

// dispatchMinerUPDF submits a PDF to the selected MinerU OCR model. MinerU 4.0
// uses the V1 upload/job API; 3.x still POSTs /file_parse and returns a zip
// body. Which of the two a service speaks is settled by its address and by
// what it says of itself when asked with its credential, both of which the
// gateway holds: the document is handed over there whole, and what came back
// is what the service produced.
func dispatchMinerUPDF(
	ctx context.Context,
	db *gorm.DB,
	filename string,
	binary []byte,
	tenantID string,
	setup schema.ParserSetup,
	modelID string,
) (parser.ParseResult, error) {
	extraction, err := readMinerUExtractionOptions(setup)
	if err != nil {
		return parser.ParseResult{}, err
	}
	// MinerU's language is an OCR engine parameter, not the caption language:
	// mineru_lang wins, then the family lang, then the engine's own default.
	// That default used to arrive implicitly through defaultSetups() - which
	// also fed captions, so a knowledge base that never chose a language got
	// Chinese captions (issue #20727). Keeping it here confines it to the engine.
	lang := common.FirstNonEmpty(getStringOr(setup, "mineru_lang", ""), getStringOr(setup, "lang", ""))
	if lang == "" {
		lang = minerUDefaultLanguage
	}
	document := protocol.ParseDocument{
		FileName:      filename,
		Content:       binary,
		Backend:       getStringOr(setup, "mineru_backend", ""),
		ServerURL:     getStringOr(setup, "mineru_server_url", ""),
		ParseMethod:   mineruAPIParseMethod(getStringOr(setup, "mineru_parse_method", "")),
		Language:      mineruLangCode(lang),
		FormulaEnable: extraction.formulaEnable,
		TableEnable:   extraction.tableEnable,
	}
	// Group failover: resolution runs once per attempt and its errors are
	// terminal; only the remote parse invocation failure flips a gp-
	// reference's current member inactive and replays once.
	type minerUTarget struct {
		// driver is the model's, and has the gateway make the parse. The
		// service's address and its credential stay there; what the model saved
		// of its engine completes what the setup names of neither.
		driver *client.Driver
		// document is the setup's, with the timeout the model saved.
		document protocol.ParseDocument
		// modelID is the model (a gp- member when modelID is a gp- group) the
		// target resolved from; the flip retires exactly this member, never a
		// re-picked one.
		modelID string
	}
	resolveTarget := func(ctx context.Context) (*minerUTarget, error) {
		driver, err := ocrDriverOf(ctx, tenantID, modelID, "MinerU")
		if err != nil {
			return nil, fmt.Errorf("parser: MinerU model: %w", err)
		}
		if !isMinerUDriver(driver) {
			return nil, fmt.Errorf(
				"parser: MinerU requires a MinerU OCR model; found %q. Please add a MinerU OCR model to your tenant", driver.Name())
		}
		target := &minerUTarget{driver: driver, document: document, modelID: gatewayModelOf(driver).modelID}
		target.document.TimeoutSeconds = int(mineruRequestTimeout(setup, driver.Resolution().Options).Seconds())
		return target, nil
	}

	var result parser.ParseResult
	err = dao.InvokeWithGroupFailover(ctx, db, tenantID, entity.ModelTypeOCR, modelID,
		resolveTarget, nil,
		func(ctx context.Context, target *minerUTarget) error {
			finish := agentruntime.TrackIO(ctx, "Parser", "remote parser", "backend=MinerU")
			parsed, invErr := target.driver.ParseDocument(ctx, target.document)
			finish()
			if invErr != nil {
				return invErr
			}
			if parsed.Mode == protocol.ParseModeFileParse {
				sizes, geometryErr := mineruPageSizes(ctx, binary)
				items, mediaWarnings, extractErr := mineruExtractJSONItems(parsed.Zip, sizes)
				if extractErr != nil {
					// The member answered and the returned archive failed to
					// convert: terminal, not a member-health signal.
					return fmt.Errorf("parser: MinerU extract: %w (%w)", extractErr, errOCRResponseTerminal)
				}

				res := mineruJSONParseResult(filename, items)
				appendMineruGeometryWarning(&res, geometryErr)
				res.Warnings = append(res.Warnings, mediaWarnings...)
				result = res
				return nil
			}
			res, resErr := finishMinerURemoteResult(ctx, filename, binary,
				&modelModule.MinerUV1Result{Markdown: parsed.Markdown, Zip: parsed.Zip})
			if resErr != nil {
				return resErr
			}
			result = res
			return nil
		}, func(t *minerUTarget) string { return t.modelID }, ocrFailoverCanRetry)
	if err != nil {
		return parser.ParseResult{}, err
	}
	return result, nil
}

func finishMinerURemoteResult(ctx context.Context, filename string, binary []byte, result *modelModule.MinerUV1Result) (parser.ParseResult, error) {
	markdown := ""
	var zipBytes []byte
	if result != nil {
		markdown = strings.TrimSpace(result.Markdown)
		zipBytes = result.Zip
	}
	var sizes map[int][2]float64
	var geometryErr error
	if len(zipBytes) > 0 {
		sizes, geometryErr = mineruPageSizes(ctx, binary)
	}
	items, mediaWarnings, extractErr := mineruExtractJSONItems(zipBytes, sizes)
	if extractErr == nil && len(items) > 0 {
		res := mineruJSONParseResult(filename, items)
		appendMineruGeometryWarning(&res, geometryErr)
		res.Warnings = append(res.Warnings, mediaWarnings...)
		return res, nil
	}
	if markdown != "" {
		return normalizePDFMarkdown(ctx, filename, result.Markdown), nil
	}
	if extractErr != nil {
		return parser.ParseResult{}, fmt.Errorf("parser: MinerU extract: %w (%w)", extractErr, errOCRResponseTerminal)
	}
	return parser.ParseResult{}, fmt.Errorf("parser: MinerU extract: no sections (%w)", errOCRResponseTerminal)
}

// appendMineruGeometryWarning records a failed page-size lookup. Without the
// lookup MinerU items keep their text and page identity but carry no
// positions, because content_list boxes are page-normalized, not PDF points.
func appendMineruGeometryWarning(res *parser.ParseResult, err error) {
	if err != nil {
		res.Warnings = append(res.Warnings, "MinerU PDF geometry unavailable: "+err.Error())
	}
}

func isMonkeyOCRPDFSelector(method, layoutLower string) bool {
	methodLower := strings.ToLower(strings.TrimSpace(method))
	if strings.Contains(methodLower, "@monkeyocrv2") || strings.HasPrefix(methodLower, "monkeyocrv2") {
		return false
	}
	if strings.Contains(layoutLower, "@monkeyocrv2") || strings.HasPrefix(layoutLower, "monkeyocrv2") {
		return false
	}
	if methodLower == "monkeyocr" || strings.HasSuffix(methodLower, "@monkeyocr") {
		return true
	}
	return selectorNamesParser(layoutLower, true, parserPrefix("monkeyocr"))
}

// isMonkeyOCRLayoutModelID reports whether a bare tenant model reference, with
// no composite hint, resolves to an OCR model driven by MonkeyOCR.
func isMonkeyOCRLayoutModelID(ctx context.Context, db *gorm.DB, tenantID, selector string) bool {
	if db == nil || strings.TrimSpace(selector) == "" || strings.Contains(selector, "@") {
		return false
	}
	return ocrDriverIs(ctx, tenantID, selector, "monkeyocr")
}

// dispatchMonkeyOCRPDF submits a PDF to the tenant's MonkeyOCR adapter
// (MinerU-compatible /file_parse ZIP) and returns markdown sections. The
// request is relayed through the gateway to the instance behind the team's
// model, and proved there the way MinerU's is: the adapter reads its credential
// from the Authorization header, so the form carries nothing of the instance's.
func dispatchMonkeyOCRPDF(
	ctx context.Context,
	db *gorm.DB,
	filename string,
	binary []byte,
	tenantID string,
	setup schema.ParserSetup,
	modelID string,
) (parser.ParseResult, error) {
	// Group failover: resolution and request setup run once per attempt and
	// their errors are terminal; only the relayed request's failure flips a
	// gp- reference's current member inactive and replays.
	type monkeyOCRTarget struct {
		driver      *client.Driver
		form        []byte
		contentType string
		timeout     time.Duration
		// modelID: the model (a gp- member when modelID is a gp- group) the
		// target resolved from; the flip retires exactly this member, never a
		// re-picked one.
		modelID string
	}
	resolveTarget := func(ctx context.Context) (*monkeyOCRTarget, error) {
		driver, err := ocrDriverOf(ctx, tenantID, modelID, "MonkeyOCR")
		if err != nil {
			return nil, fmt.Errorf("parser: MonkeyOCR model: %w", err)
		}
		if !strings.EqualFold(driver.Name(), "monkeyocr") {
			return nil, fmt.Errorf(
				"parser: MonkeyOCR requires a MonkeyOCR OCR model; found %q", driver.Name())
		}
		var options map[string]string
		if resolved := driver.Resolution(); resolved != nil {
			options = resolved.Options
		}

		// The adapter fronts MinerU's API and is configured as MinerU is: an
		// engine to run, and where that engine's model server is. What the
		// model's instance saved for the adapter comes first, then the parser
		// setup, then what was saved for MinerU, then the deployment's own.
		backend := common.FirstNonEmpty(options["monkeyocr_backend"], getStringOr(setup, "monkeyocr_backend", "vlm-engine"))
		serverURL := common.FirstNonEmpty(options["monkeyocr_server_url"], getStringOr(setup, "monkeyocr_server_url", ""),
			options["mineru_server_url"], strings.TrimSpace(common.GetEnv(common.EnvMineruServerURL)))

		// parse_method in setup selects the dispatch path; the /file_parse API mode
		// is monkeyocr_parse_method (auto, txt, ocr), mirroring mineru_parse_method.
		parseMethod := mineruAPIParseMethod(getStringOr(setup, "monkeyocr_parse_method", ""))
		lang := getStringOr(setup, "lang", "")
		if lang == "" {
			lang = getStringOr(setup, "monkeyocr_lang", "Chinese")
		}
		if err := modelModule.ValidateMinerUConfig(backend, serverURL); err != nil {
			return nil, err
		}
		// The adapter takes the whole document, as the MinerU API it fronts did
		// before either could be left out.
		form, contentType, err := modelModule.MinerUFileParseForm(modelModule.MinerUFileParse{
			Content:       binary,
			ParseMethod:   parseMethod,
			Language:      mineruLangCode(lang),
			Backend:       backend,
			ServerURL:     serverURL,
			FormulaEnable: true,
			TableEnable:   true,
		})
		if err != nil {
			return nil, fmt.Errorf("parser: MonkeyOCR request: %w", err)
		}
		return &monkeyOCRTarget{
			driver: driver, form: form, contentType: contentType,
			timeout: mineruRequestTimeout(setup, options), modelID: gatewayModelOf(driver).modelID,
		}, nil
	}

	var result parser.ParseResult
	err := dao.InvokeWithGroupFailover(ctx, db, tenantID, entity.ModelTypeOCR, modelID,
		resolveTarget, nil,
		func(ctx context.Context, target *monkeyOCRTarget) error {
			ctx, cancel := context.WithTimeout(ctx, target.timeout)
			defer cancel()
			status, zipBytes, invErr := relayDocument(ctx, target.driver, http.MethodPost, "file_parse", target.contentType, target.form)
			if invErr != nil {
				return fmt.Errorf("parser: MonkeyOCR stream: %w", invErr)
			}
			if status != http.StatusOK {
				return fmt.Errorf("parser: MonkeyOCR stream: HTTP %d: %s", status, providerErrorText(zipBytes))
			}
			sections, invErr := mineruExtractSections(zipBytes)
			if invErr != nil {
				return invErr
			}

			var parts []string
			for _, s := range sections {
				if s != "" {
					parts = append(parts, s)
				}
			}
			md := strings.Join(parts, "\n")
			result = normalizePDFMarkdown(ctx, filename, md)
			return nil
		}, func(t *monkeyOCRTarget) string { return t.modelID }, nil)
	if err != nil {
		return parser.ParseResult{}, err
	}
	return result, nil
}

// dispatchPaddleOCRPdf resolves the tenant's cloud or local OCR model and
// converts its page blocks to the structured PDF parser output.
func dispatchPaddleOCRPdf(
	ctx context.Context,
	db *gorm.DB,
	filename string,
	binary []byte,
	tenantID string,
	setup schema.ParserSetup,
	modelID string,
) (parser.ParseResult, error) {
	// Group failover: resolution and timeout setup run once per attempt and
	// their errors are terminal; only the OCRFile invocation failure flips a
	// gp- reference's current member inactive and replays once.
	type paddleOCRTarget struct {
		*gatewayModel
		ocrConfig *modelModule.OCRConfig
	}
	resolveTarget := func(ctx context.Context) (*paddleOCRTarget, error) {
		driver, err := ocrDriverOf(ctx, tenantID, modelID, "PaddleOCR")
		if err != nil {
			return nil, fmt.Errorf("parser: PaddleOCR model: %w", err)
		}
		if !isPaddleOCRDriver(driver) {
			return nil, fmt.Errorf(
				"parser: PaddleOCR requires a PaddleOCR OCR model; found %q. Please add a PaddleOCR OCR model to your tenant", driver.Name())
		}
		return &paddleOCRTarget{
			gatewayModel: gatewayModelOf(driver),
			ocrConfig:    &modelModule.OCRConfig{Timeout: paddleOCRRequestTimeout(setup, driver.Resolution().Options)},
		}, nil
	}

	var result parser.ParseResult
	err := dao.InvokeWithGroupFailover(ctx, db, tenantID, entity.ModelTypeOCR, modelID,
		resolveTarget, nil,
		func(ctx context.Context, target *paddleOCRTarget) error {
			resp, invErr := target.driver.OCRFile(ctx, target.name(), binary, &filename, nil, target.ocrConfig, nil)
			if invErr != nil {
				return fmt.Errorf("parser: PaddleOCR OCRFile: %w", invErr)
			}
			result = parser.OCRPDFResult(ctx, "PaddleOCR", filename, binary, resp)
			return nil
		}, func(t *paddleOCRTarget) string { return t.modelID }, nil)
	if err != nil {
		return parser.ParseResult{}, err
	}
	return result, result.Err
}

// paddleOCRRequestTimeout resolves the PaddleOCR parse timeout with precedence:
//  1. setup["paddleocr_timeout"] / setup["paddleocr_timeout_seconds"] (authoritative; non-empty invalid values
//     do not fall through to the model's saved settings or env)
//  2. what the model's instance saved (paddleocr_timeout, paddleocr_timeout_seconds, PADDLEOCR_TIMEOUT)
//  3. PADDLEOCR_TIMEOUT environment variable
//
// It returns 0 when no valid value is configured, which keeps the driver default (20m).
// Configured durations are clamped to [1s, 24h].
func paddleOCRRequestTimeout(setup schema.ParserSetup, options map[string]string) time.Duration {
	value := ""
	if raw, ok := setup["paddleocr_timeout"]; ok && raw != nil {
		value = strings.TrimSpace(fmt.Sprint(raw))
	}
	if value == "" {
		if raw, ok := setup["paddleocr_timeout_seconds"]; ok && raw != nil {
			value = strings.TrimSpace(fmt.Sprint(raw))
		}
	}
	if value == "" {
		value = common.FirstNonEmpty(
			options["paddleocr_timeout"],
			options["paddleocr_timeout_seconds"],
			options[common.EnvPaddleOCRTimeout],
		)
	}
	if value == "" {
		value = strings.TrimSpace(os.Getenv(common.EnvPaddleOCRTimeout))
	}
	timeout, _ := parseOCRRequestTimeout(value)
	return timeout
}

// isMiniCPMOCRModelSelector reports whether selector — a tenant model UUID or
// a model@instance@provider composite — names a MiniCPM-OCR model. A UUID
// carries no provider spelling, so it is resolved within the tenant.
func isMiniCPMOCRModelSelector(ctx context.Context, db *gorm.DB, tenantID, selector string) bool {
	return ocrDriverNamed(ctx, db, tenantID, selector, "MiniCPM-OCR", "minicpm-ocr")
}

// dispatchMiniCPMOCRPDF parses the PDF with the selected MiniCPM-OCR model and
// projects its page blocks onto the PDF pages.
func dispatchMiniCPMOCRPDF(ctx context.Context, db *gorm.DB, filename string, binary []byte, tenantID, selector string) (parser.ParseResult, error) {
	return dispatchOCRModelPDF(ctx, db, filename, binary, tenantID, selector, "MiniCPM-OCR", "minicpm-ocr", nil)
}

// isNaceOCRModelSelector reports whether selector — a tenant model UUID or
// a model@instance@provider composite — names a Nace model used as a PDF parser.
// Nace serves no image2text model, so a composite naming the provider always
// takes this path; a UUID is resolved as an OCR model within the tenant.
func isNaceOCRModelSelector(ctx context.Context, db *gorm.DB, tenantID, selector string) bool {
	return ocrDriverNamed(ctx, db, tenantID, selector, "Nace", "nace")
}

// dispatchNaceOCRPDF parses the selected pages of the PDF (all pages when
// pages is empty) with the selected Nace NDI model and projects its page
// blocks onto the PDF pages.
func dispatchNaceOCRPDF(ctx context.Context, db *gorm.DB, filename string, binary []byte, tenantID, selector string, pages [][]int) (parser.ParseResult, error) {
	return dispatchOCRModelPDF(ctx, db, filename, binary, tenantID, selector, "Nace", "nace", &modelModule.OCRConfig{Pages: pages})
}

func isMistralOCRModelSelector(ctx context.Context, db *gorm.DB, tenantID, selector string) bool {
	if strings.Contains(selector, "@") {
		return modelModule.IsMistralOCRModelReference(selector)
	}
	return ocrDriverIs(ctx, tenantID, selector, "mistral")
}

// dispatchOCRModelPDF parses the PDF with an OCR-only model whose driver
// returns page blocks, and projects them onto the PDF pages. provider names
// the model family in errors and warnings; driverName is the driver the
// selector must resolve to.
func dispatchOCRModelPDF(ctx context.Context, db *gorm.DB, filename string, binary []byte, tenantID, selector, provider, driverName string, config *modelModule.OCRConfig) (parser.ParseResult, error) {
	if tenantID == "" {
		return parser.ParseResult{}, fmt.Errorf("parser: %s requires tenant_id", provider)
	}
	// Group failover: resolution runs once per attempt and its errors are
	// terminal; only the OCRFile invocation failure flips a gp- reference's
	// current member inactive and replays once.
	type ocrModelTarget struct {
		*gatewayModel
	}
	resolveTarget := func(ctx context.Context) (*ocrModelTarget, error) {
		driver, err := gatewayDriver(ctx, tenantID, entity.ModelTypeOCR, selector)
		if err != nil {
			return nil, fmt.Errorf("parser: %s model: %w", provider, err)
		}
		if driver.Name() != driverName {
			return nil, fmt.Errorf("parser: %s requires a %s OCR model; found %q", provider, provider, driver.Name())
		}
		return &ocrModelTarget{gatewayModel: gatewayModelOf(driver)}, nil
	}

	var result parser.ParseResult
	err := dao.InvokeWithGroupFailover(ctx, db, tenantID, entity.ModelTypeOCR, selector,
		resolveTarget, nil,
		func(ctx context.Context, target *ocrModelTarget) error {
			resp, invErr := target.driver.OCRFile(ctx, target.name(), binary, nil, nil, config, nil)
			if invErr != nil {
				return fmt.Errorf("parser: %s OCRFile: %w", provider, invErr)
			}
			result = parser.OCRPDFResult(ctx, provider, filename, binary, resp)
			return nil
		}, func(t *ocrModelTarget) string { return t.modelID }, nil)
	if err != nil {
		return parser.ParseResult{}, err
	}
	return result, result.Err
}

// mineruLangCode maps a human-readable language name to a MinerU lang code,
// mirroring the upstream LANGUAGE_TO_MINERU_MAP mapping.
func mineruLangCode(lang string) string {
	switch strings.ToLower(lang) {
	case "english":
		return "en"
	case "chinese":
		return "ch"
	case "traditional chinese":
		return "chinese_cht"
	case "japanese":
		return "japan"
	case "korean":
		return "korean"
	case "russian", "ukrainian":
		return "east_slavic"
	default:
		return "ch"
	}
}

// mineruAPIParseMethod constrains the /file_parse form field to the values
// the MinerU API accepts (auto, txt, ocr), mirroring
// MinerUParseMethod. The value comes from the parser setup's dedicated
// mineru_parse_method option; the setup's parse_method is a dispatch
// selector ("mineru", a composite selector, or a tenant model UUID), never
// an API method, so anything unrecognized falls back to the API default.
func mineruAPIParseMethod(raw string) string {
	method := strings.ToLower(strings.TrimSpace(raw))
	switch method {
	case "auto", "txt", "ocr":
		return method
	}
	return "auto"
}

// mineruDefaultTimeout bounds a single /file_parse upload or V1 parse cycle. It matches the
// MinerU 4 V1 parse budget so both API generations give up at the same point when unset.
const mineruDefaultTimeout = 30 * time.Minute

// clampMinerUTimeout clamps duration into a safe operational window [1s, 24h],
// preventing tiny-duration/zero deadline panics or numeric overflow.
func clampMinerUTimeout(d time.Duration) time.Duration {
	if d <= 0 {
		return mineruDefaultTimeout
	}
	return parser.ClampMinerUTimeout(d)
}

// mineruRequestTimeout resolves the MinerU parse timeout with precedence:
//  1. setup["mineru_timeout"] / setup["mineru_timeout_seconds"] (authoritative; non-empty invalid values
//     do not fall through to env or API config and fall back to mineruDefaultTimeout)
//  2. what the model's instance saved (mineru_timeout, mineru_timeout_seconds, MINERU_TIMEOUT, MINERU_TIMEOUT_SECONDS)
//  3. Environment variables (MINERU_TIMEOUT, MINERU_TIMEOUT_SECONDS)
//  4. mineruDefaultTimeout (30m)
//
// Parsed non-default durations are clamped to [1s, 24h] to safeguard against overflow and micro-durations.
func mineruRequestTimeout(setup schema.ParserSetup, options map[string]string) time.Duration {
	value := ""
	if raw, ok := setup["mineru_timeout"]; ok && raw != nil {
		value = strings.TrimSpace(fmt.Sprint(raw))
	}
	if value == "" {
		if raw, ok := setup["mineru_timeout_seconds"]; ok && raw != nil {
			value = strings.TrimSpace(fmt.Sprint(raw))
		}
	}
	if value == "" {
		value = common.FirstNonEmpty(
			options["mineru_timeout"],
			options["mineru_timeout_seconds"],
			options[common.EnvMineruTimeout],
			options["MINERU_TIMEOUT_SECONDS"],
		)
	}
	if value == "" {
		value = os.Getenv(common.EnvMineruTimeout)
	}
	if value == "" {
		value = os.Getenv("MINERU_TIMEOUT_SECONDS")
	}
	if timeout, ok := parseOCRRequestTimeout(strings.TrimSpace(value)); ok {
		return timeout
	}
	return mineruDefaultTimeout
}

// parseOCRRequestTimeout reads a timeout given as seconds or as a duration string and clamps it
// to [1s, 24h]. It reports false for an empty, non-positive, or unparseable value.
func parseOCRRequestTimeout(value string) (time.Duration, bool) {
	minSec := parser.MinMinerURequestTimeout.Seconds()
	maxSec := parser.MaxMinerURequestTimeout.Seconds()
	if seconds, err := strconv.Atoi(value); err == nil && seconds > 0 {
		if float64(seconds) < minSec {
			return parser.MinMinerURequestTimeout, true
		}
		if float64(seconds) > maxSec {
			return parser.MaxMinerURequestTimeout, true
		}
		return clampMinerUTimeout(time.Duration(seconds) * time.Second), true
	}
	if seconds, err := strconv.ParseFloat(value, 64); err == nil && seconds > 0 {
		if seconds < minSec {
			return parser.MinMinerURequestTimeout, true
		}
		if seconds > maxSec {
			return parser.MaxMinerURequestTimeout, true
		}
		return clampMinerUTimeout(time.Duration(seconds * float64(time.Second))), true
	}
	if d, err := time.ParseDuration(value); err == nil && d > 0 {
		return clampMinerUTimeout(d), true
	}
	return 0, false
}

const (
	// mineruMaxMiddleBytes bounds middle.json, which carries the full
	// layout/span payload and can legitimately reach tens of megabytes on
	// long documents, while still refusing a zip-bomb-sized member.
	mineruMaxMiddleBytes = 64 << 20
)

// mineruContentBBoxScale is the divisor MinerU applies when writing
// content_list bboxes: each edge is normalized to 0-1000 over the page box.
const mineruContentBBoxScale = 1000.0

// mineruExtractJSONItems reads MinerU content_list.json, or MinerU 4
// structured_content.json when the zip has no content list, and emits JSON
// parser items with captions and 1-indexed _pdf_positions so jump-to-source
// works like DeepDoc. Zip figure bytes are not inlined here; the chunker crops
// from the source PDF using positions. pdfPageSizes comes from the source PDF
// (pdfium); middle.json in the zip fills any missing pages.
func mineruExtractJSONItems(zipBytes []byte, pdfPageSizes map[int][2]float64) ([]map[string]any, []string, error) {
	zipReader, err := zip.NewReader(bytes.NewReader(zipBytes), int64(len(zipBytes)))
	if err != nil {
		return nil, nil, fmt.Errorf("open zip: %w", err)
	}
	budget := media.NewBudget()

	images := make(map[string]*zip.File)
	var contentList, middleJSON, structured []byte
	for _, f := range zipReader.File {
		name := strings.ReplaceAll(f.Name, "\\", "/")
		switch {
		case strings.HasSuffix(name, "content_list.json") && len(contentList) == 0:
			contentList, err = readPDFZipFile(f)
		case strings.HasSuffix(name, "structured_content.json") && len(structured) == 0:
			structured, err = readPDFZipFile(f)
		}
		if err != nil {
			return nil, nil, err
		}
		// middle.json is optional: it only carries page_size, which lets
		// positions be converted to points. A zip without it keeps the
		// pre-existing passthrough behavior instead of failing the parse,
		// and so does an oversized (or lying-header) member.
		if strings.HasSuffix(name, "middle.json") && len(middleJSON) == 0 {
			if data, ok := mineruReadBounded(f, mineruMaxMiddleBytes); ok {
				middleJSON = data
			}
		}
		if strings.HasPrefix(strings.ToLower(mime.TypeByExtension(path.Ext(name))), "image/") {
			clean := strings.TrimPrefix(path.Clean(name), "./")
			images[clean] = f
			images[name] = f
			base := path.Base(name)
			if existing, ok := images[base]; !ok || existing.Name == f.Name {
				images[base] = f
			}
		}
	}

	var rawItems []map[string]any
	switch {
	case len(contentList) > 0:
		if err = json.Unmarshal(contentList, &rawItems); err != nil {
			return nil, nil, fmt.Errorf("parse content_list.json: %w", err)
		}
	case len(structured) > 0:
		rawItems, err = mineruItemsFromStructuredContent(structured)
		if err != nil {
			return nil, nil, err
		}
	default:
		return nil, nil, fmt.Errorf("content_list.json not found in MinerU zip")
	}

	pageSizes := mergeMineruPageSizes(pdfPageSizes, mineruPageSizesFromMiddleJSON(middleJSON))
	out := make([]map[string]any, 0, len(rawItems))
	var zipOnlyOmitted int
	for _, item := range rawItems {
		converted := mineruContentItemToJSONBudget(item, images, pageSizes, budget)
		if converted != nil {
			out = append(out, converted)
			continue
		}
		if mineruZipOnlyFigureSkipped(item, images, pageSizes) {
			zipOnlyOmitted++
		}
	}
	if len(out) == 0 {
		return nil, nil, fmt.Errorf("MinerU zip contained no usable content_list items")
	}
	warnings := budget.Warnings()
	if zipOnlyOmitted > 0 {
		warnings = append(warnings, fmt.Sprintf(
			"omitted %d MinerU figure(s) with zip bytes but no PDF crop region",
			zipOnlyOmitted,
		))
	}
	return out, warnings, nil
}

// mineruExtractSections reads MinerU content_list.json from a zip archive
// and extracts plain text blocks, mirroring _transfer_to_sections
// Used by MonkeyOCR v1 /file_parse dispatch when returning markdown sections.
func mineruExtractSections(zipBytes []byte) ([]string, error) {
	zipReader, err := zip.NewReader(bytes.NewReader(zipBytes), int64(len(zipBytes)))
	if err != nil {
		return nil, fmt.Errorf("open zip: %w", err)
	}

	var contentList []byte
	for _, f := range zipReader.File {
		if strings.HasSuffix(f.Name, "content_list.json") {
			rc, openErr := f.Open()
			if openErr != nil {
				continue
			}
			contentList, _ = io.ReadAll(rc)
			_ = rc.Close()
			break
		}
	}
	if len(contentList) == 0 {
		return nil, fmt.Errorf("content_list.json not found in MinerU zip")
	}

	var items []map[string]any
	if err = json.Unmarshal(contentList, &items); err != nil {
		return nil, fmt.Errorf("parse content_list.json: %w", err)
	}

	var sections []string
	for _, item := range items {
		typ, _ := item["type"].(string)
		switch typ {
		case "text":
			if text, ok := item["text"].(string); ok {
				sections = append(sections, text)
			}
		case "table":
			if tb, ok := item["table_body"].(string); ok {
				sections = append(sections, tb)
			}
			for _, caption := range stringSlice(item["table_caption"]) {
				sections = append(sections, caption)
			}
		case "image":
			for _, caption := range stringSlice(item["image_caption"]) {
				sections = append(sections, caption)
			}
			if desc, ok := item["vlm_description"].(string); ok && desc != "" {
				sections = append(sections, desc)
			}
		case "equation", "code":
			if text, ok := item["text"].(string); ok {
				sections = append(sections, text)
			}
		case "list":
			for _, li := range stringSlice(item["list_items"]) {
				sections = append(sections, li)
			}
		default:
			if text, ok := item["text"].(string); ok {
				sections = append(sections, text)
			}
		}
	}
	return sections, nil
}

// readPDFZipFile reads one member of a PDF parser response archive.
func readPDFZipFile(f *zip.File) ([]byte, error) {
	rc, err := f.Open()
	if err != nil {
		return nil, fmt.Errorf("open %s: %w", f.Name, err)
	}
	body, err := io.ReadAll(rc)
	if closeErr := rc.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", f.Name, err)
	}
	return body, nil
}

func mineruItemsFromStructuredContent(raw []byte) ([]map[string]any, error) {
	var doc struct {
		Pages []struct {
			PageIdx int              `json:"page_idx"`
			Blocks  []map[string]any `json:"blocks"`
		} `json:"pages"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		return nil, fmt.Errorf("parse structured_content.json: %w", err)
	}
	items := make([]map[string]any, 0)
	for _, page := range doc.Pages {
		for _, block := range page.Blocks {
			if item := mineruStructuredBlockToContentItem(page.PageIdx, block); item != nil {
				items = append(items, item)
			}
		}
	}
	return items, nil
}

func mineruStructuredBlockToContentItem(pageIdx int, block map[string]any) map[string]any {
	typ, _ := block["type"].(string)
	typ = strings.ToLower(strings.TrimSpace(typ))
	switch typ {
	case "header", "footer", "page_number", "page-header", "page-footer", "page_header", "page_footer", "aside_text", "discarded":
		return nil
	}
	content, _ := block["content"].(string)
	captions := mineruAnnotationTexts(block["captions"])
	footnotes := mineruAnnotationTexts(block["footnotes"])
	item := map[string]any{"page_idx": pageIdx}
	if bbox := mineruScaleStructuredBBox(block["bbox"]); bbox != nil {
		item["bbox"] = bbox
	}
	switch typ {
	case "doc_title", "paragraph_title":
		item["type"] = "title"
		item["text"] = content
	case "table":
		item["type"] = "table"
		item["table_body"] = content
		item["table_caption"] = captions
		item["table_footnote"] = footnotes
	case "image":
		item["type"] = "image"
		item["image_caption"] = captions
		item["image_footnote"] = footnotes
		if strings.TrimSpace(content) != "" {
			item["vlm_description"] = content
		}
		mineruApplyImageSource(item, block["image_source"])
	case "chart":
		item["type"] = "chart"
		item["chart_caption"] = captions
		item["chart_footnote"] = footnotes
		if strings.TrimSpace(content) != "" {
			item["vlm_description"] = content
		}
		mineruApplyImageSource(item, block["image_source"])
	case "list":
		item["type"] = "list"
		if content != "" {
			item["list_items"] = []any{content}
		}
	case "code":
		item["type"] = "code"
		item["code_body"] = content
	default:
		item["type"] = typ
		item["text"] = content
		mineruApplyImageSource(item, block["image_source"])
	}
	return item
}

func mineruAnnotationTexts(raw any) []any {
	items, ok := raw.([]any)
	if !ok {
		return nil
	}
	out := make([]any, 0, len(items))
	for _, item := range items {
		switch value := item.(type) {
		case string:
			if strings.TrimSpace(value) != "" {
				out = append(out, value)
			}
		case map[string]any:
			if text, _ := value["content"].(string); strings.TrimSpace(text) != "" {
				out = append(out, text)
			}
		}
	}
	return out
}

func mineruApplyImageSource(item map[string]any, raw any) {
	source, _ := raw.(string)
	source = strings.TrimSpace(source)
	if source == "" {
		return
	}
	if strings.HasPrefix(source, "data:") {
		item["image_data_uri"] = source
		return
	}
	item["img_path"] = source
}

// mineruScaleStructuredBBox maps MinerU 4 structured_content boxes (0-1) onto
// the 0-1000 space used by content_list before PDF-point conversion.
func mineruScaleStructuredBBox(raw any) []any {
	bbox := mineruJSONFloatSlice(raw)
	if len(bbox) < 4 {
		return nil
	}
	maxValue := bbox[0]
	for _, value := range bbox[1:] {
		if value > maxValue {
			maxValue = value
		}
	}
	if maxValue <= 1 {
		for i, value := range bbox {
			bbox[i] = value * mineruContentBBoxScale
		}
	}
	out := make([]any, len(bbox))
	for i, value := range bbox {
		out[i] = value
	}
	return out
}

// mineruPageSizesFromMiddleJSON parses the per-page page_size ([width, height]
// in PDF points, written by MinerU's pdfium page.get_size()) out of
// middle.json, keyed by 0-based page_idx. A map rather than a slice because
// partial jobs are legal and preserve the source page indices, so pdf_info can
// be sparse (entries for pages 5 and 6 only). Entries without a usable page_idx
// fall back to their position in pdf_info. Returns nil when middle.json is
// absent or unparseable.
func mineruPageSizesFromMiddleJSON(middleJSON []byte) map[int][2]float64 {
	if len(middleJSON) == 0 {
		return nil
	}
	var parsed struct {
		PdfInfo []struct {
			PageIdx  *int      `json:"page_idx"`
			PageSize []float64 `json:"page_size"`
		} `json:"pdf_info"`
	}
	if err := json.Unmarshal(middleJSON, &parsed); err != nil || len(parsed.PdfInfo) == 0 {
		return nil
	}
	sizes := make(map[int][2]float64, len(parsed.PdfInfo))
	for i, page := range parsed.PdfInfo {
		if len(page.PageSize) < 2 {
			continue
		}
		idx := i
		if page.PageIdx != nil && *page.PageIdx >= 0 {
			idx = *page.PageIdx
		}
		sizes[idx] = [2]float64{page.PageSize[0], page.PageSize[1]}
	}
	if len(sizes) == 0 {
		return nil
	}
	return sizes
}

func mergeMineruPageSizes(pdfSizes, middleSizes map[int][2]float64) map[int][2]float64 {
	if len(pdfSizes) == 0 {
		return middleSizes
	}
	if len(middleSizes) == 0 {
		return pdfSizes
	}
	out := make(map[int][2]float64, len(pdfSizes)+len(middleSizes))
	for idx, size := range middleSizes {
		out[idx] = size
	}
	for idx, size := range pdfSizes {
		out[idx] = size
	}
	return out
}

// mineruContentItemToJSON converts one MinerU content_list item without a
// media budget. Tests and helpers that do not collect run warnings use this
// wrapper; production extraction goes through mineruContentItemToJSONBudget.
func mineruContentItemToJSON(item map[string]any, images map[string]*zip.File, pageSizes map[int][2]float64) map[string]any {
	return mineruContentItemToJSONBudget(item, images, pageSizes, nil)
}

// mineruContentItemToJSONBudget converts one content_list item. Figure bytes
// from the MinerU zip are not inlined on this JSON path; when budget is set
// (extract path) structured data-URI payloads are checked against the shared
// media limits and omitted with warnings instead of being copied into items.
func mineruContentItemToJSONBudget(item map[string]any, images map[string]*zip.File, pageSizes map[int][2]float64, budget *media.Budget) map[string]any {
	typ, _ := item["type"].(string)
	typ = strings.ToLower(strings.TrimSpace(typ))
	switch typ {
	case "header", "footer", "page_number", "page-header", "page-footer", "discarded":
		return nil
	}

	text := mineruItemText(item, typ)
	docType := "text"
	// External MinerU labels are mapped explicitly. Unknown labels must not
	// acquire parser block-kind semantics implicitly; list/code are real
	// structural types and stay structural.
	layout := "text"
	switch typ {
	case "title":
		layout = "title"
	case "list":
		layout = "list"
	case "code":
		layout = "code"
	case "equation":
		layout = "equation"
	case "image", "chart":
		docType = "image"
		layout = "figure"
		if dataURI, _ := item["image_data_uri"].(string); strings.HasPrefix(dataURI, "data:") {
			if budget != nil {
				mineruAccountStructuredDataURI(budget, dataURI)
			}
		}
		hasCropRegion := len(mineruItemPositions(item, pageSizes)) > 0
		// Zip figure bytes are not inlined on this path; keep captionless items
		// only when they still have a PDF crop box (or non-empty text above).
		if text == "" && !hasCropRegion {
			return nil
		}
	case "table":
		docType = "table"
		layout = "table"
		if text == "" {
			return nil
		}
	default:
		if text == "" {
			return nil
		}
	}

	jsonItem := map[string]any{
		"text":         text,
		"doc_type_kwd": docType,
		"layout":       layout,
	}
	if typ == "title" {
		if lvl, ok := mineruJSONInt(item["level"]); ok && lvl > 0 {
			jsonItem["heading_level"] = lvl
		} else if lvl, ok := mineruJSONInt(item["heading_level"]); ok && lvl > 0 {
			jsonItem["heading_level"] = lvl
		} else {
			trimmed := strings.TrimSpace(text)
			level := 0
			for level < len(trimmed) && trimmed[level] == '#' {
				level++
			}
			if level > 0 && level <= 6 && (level == len(trimmed) || trimmed[level] == ' ') {
				jsonItem["heading_level"] = level
			}
		}
	}
	// MinerU folds its own VLM description into text for image/chart items.
	// Mark them so the shared vision enhancement skips them instead of
	// appending a second model description.
	if typ == "image" || typ == "chart" {
		if desc, _ := item["vlm_description"].(string); strings.TrimSpace(desc) != "" {
			jsonItem[backendDescribedKey] = true
		}
	}
	// Page identity does not depend on geometry: it drives table placement and
	// page_count even when positions cannot be produced.
	if pageIdx, ok := mineruJSONInt(item["page_idx"]); ok && pageIdx >= 0 {
		jsonItem["page_number"] = pageIdx + 1
	}
	if positions := mineruItemPositions(item, pageSizes); len(positions) > 0 {
		jsonItem["_pdf_positions"] = positions
		jsonItem["positions"] = positions
	}
	if typ == "table" {
		body, _ := item["table_body"].(string)
		if table, err := tableutil.ParseTableHTML(body); err == nil && table != nil && len(table.Grid) > 0 {
			caption := strings.Join(stringSlice(item["table_caption"]), "\n")
			if caption != "" && caption != table.Caption {
				table.Caption = strings.TrimSpace(table.Caption + "\n" + caption)
			}
			if page, ok := jsonItem["page_number"].(int); ok {
				table.Page = page
			}
			jsonItem["table"] = table
			jsonItem["text"] = strings.Join(stringSlice(item["table_footnote"]), "\n")
		}
	}
	return jsonItem
}

// mineruZipOnlyFigureSkipped reports a captionless MinerU figure that had a zip
// member but no PDF crop region. Those bytes are intentionally not inlined, so
// the item is omitted with a parse warning instead of producing an empty chunk.
func mineruZipOnlyFigureSkipped(item map[string]any, images map[string]*zip.File, pageSizes map[int][2]float64) bool {
	typ, _ := item["type"].(string)
	typ = strings.ToLower(strings.TrimSpace(typ))
	if typ != "image" && typ != "chart" {
		return false
	}
	if mineruItemText(item, typ) != "" {
		return false
	}
	if len(mineruItemPositions(item, pageSizes)) > 0 {
		return false
	}
	imgPath, _ := item["img_path"].(string)
	return imgPath != "" && mineruZipImageFile(images, imgPath) != nil
}

// mineruItemText assembles the searchable text MinerU attaches to one
// content_list item before it is converted into a parser JSON item.
func mineruItemText(item map[string]any, typ string) string {
	var parts []string
	switch typ {
	case "table":
		if tb, ok := item["table_body"].(string); ok {
			parts = append(parts, tb)
		}
		parts = append(parts, stringSlice(item["table_caption"])...)
		parts = append(parts, stringSlice(item["table_footnote"])...)
	case "image":
		parts = append(parts, stringSlice(item["image_caption"])...)
		parts = append(parts, stringSlice(item["image_footnote"])...)
		if desc, ok := item["vlm_description"].(string); ok && strings.TrimSpace(desc) != "" {
			parts = append(parts, desc)
		}
	case "chart":
		parts = append(parts, stringSlice(item["chart_caption"])...)
		parts = append(parts, stringSlice(item["chart_footnote"])...)
		if desc, ok := item["vlm_description"].(string); ok && strings.TrimSpace(desc) != "" {
			parts = append(parts, desc)
		}
	case "list":
		parts = append(parts, stringSlice(item["list_items"])...)
	case "code":
		if body, ok := item["code_body"].(string); ok && body != "" {
			parts = append(parts, body)
		} else if text, ok := item["text"].(string); ok {
			parts = append(parts, text)
		}
		parts = append(parts, stringSlice(item["code_caption"])...)
	default:
		if text, ok := item["text"].(string); ok {
			parts = append(parts, text)
		}
	}
	return strings.TrimSpace(strings.Join(parts, "\n"))
}

// mineruItemPositions converts MinerU page/bbox fields into the shared
// _pdf_positions matrix used by jump-to-source and on-demand PDF cropping.
func mineruItemPositions(item map[string]any, pageSizes map[int][2]float64) [][]any {
	if raw, ok := item["_mineru_positions"].([]any); ok {
		var out [][]any
		for _, entry := range raw {
			posMap, ok := entry.(map[string]any)
			if !ok {
				continue
			}
			if pos := mineruBBoxPosition(posMap["page_idx"], posMap["bbox"], pageSizes); pos != nil {
				out = append(out, pos)
			}
		}
		if len(out) > 0 {
			return out
		}
	}
	if pos := mineruBBoxPosition(item["page_idx"], item["bbox"], pageSizes); pos != nil {
		return [][]any{pos}
	}
	return nil
}

// mineruBBoxPosition converts a content_list bbox ([x0, top, x1, bottom],
// 0-1000 normalized) into the 1-based [page, left, right, top, bottom] row in
// PDF points. The page size is required: emitting the normalized values as-is
// misaligns jump-to-source highlights (issues #21220, #21488).
func mineruBBoxPosition(pageRaw, bboxRaw any, pageSizes map[int][2]float64) []any {
	pageIdx, ok := mineruJSONInt(pageRaw)
	if !ok || pageIdx < 0 {
		return nil
	}
	size, ok := pageSizes[pageIdx]
	if !ok || size[0] <= 0 || size[1] <= 0 {
		return nil
	}
	bbox := mineruJSONFloatSlice(bboxRaw)
	if len(bbox) < 4 {
		return nil
	}
	x0, top, x1, bott := bbox[0], bbox[1], bbox[2], bbox[3]
	if x0 > x1 {
		x0, x1 = x1, x0
	}
	if top > bott {
		top, bott = bott, top
	}
	scaleX := size[0] / mineruContentBBoxScale
	scaleY := size[1] / mineruContentBBoxScale
	left := math.Max(0, math.Min(size[0], x0*scaleX))
	right := math.Max(0, math.Min(size[0], x1*scaleX))
	topPt := math.Max(0, math.Min(size[1], top*scaleY))
	bottomPt := math.Max(0, math.Min(size[1], bott*scaleY))
	if right <= left || bottomPt <= topPt {
		return nil
	}
	return []any{pageIdx + 1, left, right, topPt, bottomPt}
}

func mineruJSONInt(raw any) (int, bool) {
	switch v := raw.(type) {
	case int:
		return v, true
	case int64:
		return int(v), true
	case float64:
		return int(v), true
	case json.Number:
		n, err := v.Int64()
		return int(n), err == nil
	default:
		return 0, false
	}
}

func mineruJSONFloatSlice(raw any) []float64 {
	switch v := raw.(type) {
	case []any:
		out := make([]float64, 0, len(v))
		for _, item := range v {
			switch n := item.(type) {
			case float64:
				out = append(out, n)
			case int:
				out = append(out, float64(n))
			case int64:
				out = append(out, float64(n))
			case json.Number:
				f, err := n.Float64()
				if err != nil {
					return nil
				}
				out = append(out, f)
			default:
				return nil
			}
		}
		return out
	case []float64:
		return v
	case []int:
		out := make([]float64, len(v))
		for i, n := range v {
			out[i] = float64(n)
		}
		return out
	default:
		return nil
	}
}

// mineruReadBounded reads a zip member, refusing anything that is empty or
// larger than limit bytes. The size is checked both against the declared
// uncompressed size and against the bytes actually produced, since a
// hostile member can understate the former.
func mineruReadBounded(f *zip.File, limit int64) ([]byte, bool) {
	if f == nil || f.UncompressedSize64 > uint64(limit) {
		return nil, false
	}
	rc, err := f.Open()
	if err != nil {
		return nil, false
	}
	data, err := io.ReadAll(io.LimitReader(rc, limit+1))
	rc.Close()
	if err != nil || len(data) == 0 || int64(len(data)) > limit {
		return nil, false
	}
	return data, true
}

// mineruZipImageFile resolves a MinerU img_path against the zip image index.
func mineruZipImageFile(images map[string]*zip.File, imgPath string) *zip.File {
	imgPath = strings.TrimSpace(strings.ReplaceAll(imgPath, "\\", "/"))
	if imgPath == "" {
		return nil
	}
	candidates := []string{imgPath, path.Base(imgPath), strings.TrimPrefix(path.Clean(imgPath), "./")}
	for _, key := range candidates {
		if f, ok := images[key]; ok {
			return f
		}
	}
	return nil
}

// mineruAccountStructuredDataURI applies the shared media budget to a
// structured image_data_uri without copying it into parser items. Valid payloads
// above the per-image limit are recorded as omissions; malformed payloads are
// ignored.
func mineruAccountStructuredDataURI(budget *media.Budget, dataURI string) {
	if budget == nil {
		return
	}
	decodedSize, ok := media.DataImageDecodedSize(dataURI)
	if !ok {
		return
	}
	if decodedSize > media.ImageMaxBytes() {
		_, _ = budget.ReserveOccurrence(media.Size(decodedSize))
		return
	}
	reservation, admission := budget.ReserveOccurrence(media.UnknownSize)
	if admission != media.Admitted {
		return
	}
	_ = reservation.Commit(media.Size(decodedSize))
}

// mineruZipImageDataURI inlines a zip image as a data URI. Production MinerU
// JSON extraction does not call this; it is used by unit tests and keeps the
// shared media.Budget semantics when budget is non-nil.
func mineruZipImageDataURI(images map[string]*zip.File, imgPath string, budget *media.Budget) string {
	file := mineruZipImageFile(images, imgPath)
	limit := int64(media.ImageMaxBytes())
	if file == nil || file.UncompressedSize64 > uint64(limit) {
		return ""
	}
	var reservation *media.Reservation
	if budget != nil {
		var admission media.Admission
		reservation, admission = budget.ReserveOccurrence(media.UnknownSize)
		if admission != media.Admitted {
			return ""
		}
	}
	data, ok := mineruReadBounded(file, limit)
	if !ok {
		return ""
	}
	if budget != nil && !reservation.Commit(media.Size(len(data))) {
		return ""
	}
	mediaType := mime.TypeByExtension(path.Ext(file.Name))
	if mediaType == "" {
		mediaType = http.DetectContentType(data)
	}
	return fmt.Sprintf("data:%s;base64,%s", mediaType, base64.StdEncoding.EncodeToString(data))
}

// mineruJSONParseResult wraps extracted MinerU JSON items in the shared parser
// ParseResult envelope, including page_count derived from item positions.
func mineruJSONParseResult(filename string, items []map[string]any) parser.ParseResult {
	return parser.ParseResult{
		File: map[string]any{
			"name":         filename,
			"page_count":   mineruItemPageCount(items),
			"outline":      []map[string]any{},
			"parse_method": "mineru",
		},
		JSON: parser.MapsToItems(items),
	}
}

func mineruItemPageCount(items []map[string]any) int {
	maxPage := 0
	for _, item := range items {
		if page, ok := mineruJSONInt(item["page_number"]); ok && page > maxPage {
			maxPage = page
		}
	}
	return maxPage
}

func stringSlice(raw any) []string {
	switch v := raw.(type) {
	case []any:
		var out []string
		for _, s := range v {
			if str, ok := s.(string); ok {
				out = append(out, str)
			}
		}
		return out
	case []string:
		return v
	}
	return nil
}

func resolvePDFVisionModelID(setup schema.ParserSetup) (string, bool) {
	if setup == nil {
		return "", false
	}
	if raw, ok := setup["parse_method"].(string); ok {
		method := strings.TrimSpace(raw)
		if method != "" && !parser.IsPDFParseMethod(method) {
			return method, true
		}
	}
	if raw, ok := setup["layout_recognizer"].(string); ok {
		method := strings.TrimSpace(raw)
		if method != "" && !parser.IsPDFParseMethod(method) {
			return method, true
		}
	}
	return "", false
}

func dispatchPDFVision(
	ctx context.Context,
	db *gorm.DB,
	filename string,
	binary []byte,
	tenantID string,
	modelID string,
	pages [][]int,
) (parser.ParseResult, error) {
	renderedPages, err := pdfVisionPageRenderer(binary, pages)
	if err != nil {
		return parser.ParseResult{}, fmt.Errorf("parser: pdf vision render: %w", err)
	}
	// Readiness gate: fail fast on an unresolvable model before a page is asked.
	if _, err := gatewayDriver(ctx, tenantID, entity.ModelTypeImage2Text, modelID); err != nil {
		return parser.ParseResult{}, fmt.Errorf("parser: pdf vision model %q: %w", modelID, err)
	}
	// Group failover: each page invocation re-resolves so a gp- reference
	// re-picks the current member; only a member-targeted invocation failure
	// flips it inactive and replays.
	_, refIsGroup := common.ParseGroupModelRef(modelID)
	resolveTarget := func(ctx context.Context) (*gatewayModel, error) {
		driver, err := gatewayDriver(ctx, tenantID, entity.ModelTypeImage2Text, modelID)
		if err != nil {
			return nil, fmt.Errorf("parser: pdf vision model %q: %w", modelID, err)
		}
		model := gatewayModelOf(driver)
		model.fromGroup = refIsGroup
		return model, nil
	}
	promptTemplate, err := pdfVisionPromptLoader("vision_llm_describe_prompt")
	if err != nil {
		return parser.ParseResult{}, fmt.Errorf("parser: load vision prompt: %w", err)
	}

	items := make([]map[string]any, 0, len(renderedPages))
	for _, page := range renderedPages {
		prompt := renderPDFVisionPrompt(promptTemplate, page.PageNumber)
		var target *gatewayModel
		var resp *modelModule.ChatResponse
		err = dao.InvokeWithGroupFailover(ctx, db, tenantID, entity.ModelTypeImage2Text, modelID,
			func(ctx context.Context) (*gatewayModel, error) {
				target = nil
				return resolveTarget(ctx)
			}, nil,
			func(ctx context.Context, t *gatewayModel) error {
				target = t
				r, invErr := pdfVisionChatInvoker(ctx, t, buildPDFVisionMessages(prompt, page.ImageURL))
				resp = r
				return invErr
			},
			func(t *gatewayModel) string { return t.modelID },
			func(failErr error) bool {
				return target != nil && target.fromGroup && groupModelFailoverCanRetry(failErr)
			})
		if err != nil {
			return parser.ParseResult{}, fmt.Errorf("parser: pdf vision page %d: %w", page.PageNumber, err)
		}
		text := extractVisionAnswer(resp)
		positions := [][]any{{page.PageNumber, 0.0, page.WidthPts, 0.0, page.HeightPts}}
		items = append(items, map[string]any{
			"text":           text,
			"doc_type_kwd":   "text",
			"page_number":    page.PageNumber,
			"_pdf_positions": positions,
			"positions":      positions,
		})
	}

	fileMeta := map[string]any{
		"name":         filename,
		"page_count":   len(renderedPages),
		"outline":      []map[string]any{},
		"parse_method": modelID,
	}
	return parser.ParseResult{
		File: fileMeta,
		JSON: parser.MapsToItems(items),
	}, nil
}

func buildPDFVisionMessages(prompt string, imageURL string) []modelModule.Message {
	return []modelModule.Message{{
		Role: "user",
		Content: []interface{}{
			map[string]any{"type": "text", "text": prompt},
			map[string]any{"type": "image_url", "image_url": map[string]any{"url": imageURL}},
		},
	}}
}

// pdfVisionChatInvoker asks a vision model for a page, as a chat that is given
// the page as an image.
func pdfVisionChatInvoker(ctx context.Context, model *gatewayModel, messages []modelModule.Message) (*modelModule.ChatResponse, error) {
	vision := true
	finish := agentruntime.TrackIO(ctx, "Parser", "VLM", "media=pdf")
	resp, err := model.chat().ChatWithMessages(ctx, messages, &modelModule.ChatConfig{Vision: &vision}, nil)
	finish()
	return resp, err
}

// renderPDFVisionPrompt only renders page metadata. The full-page PDF vision
// prompt is a transcription contract that preserves the document's original
// language; dataset-language instructions apply to figure descriptions in
// maybeDispatchVisionEnhancement instead.
func renderPDFVisionPrompt(template string, page int) string {
	rendered := strings.ReplaceAll(template, "{{ page }}", fmt.Sprintf("%d", page))
	rendered = strings.ReplaceAll(rendered, "{{page}}", fmt.Sprintf("%d", page))
	return rendered
}

// isMinerUDriver reports whether the model driver is a MinerU variant
// (remote mineru.net or local mineru).
func isMinerUDriver(driver modelModule.ModelDriver) bool {
	switch strings.ToLower(driver.Name()) {
	case "mineru", "mineru.net":
		return true
	}
	return false
}

// isMinerULayoutModelID reports whether selector - a bare tenant model UUID
// with no "model@instance@provider" composite hint - resolves to an active
// OCR model driven by a MinerU provider (remote mineru.net or local mineru).
// The raw UUID carries no provider spelling, so it must be resolved before
// the dispatch path is chosen instead of falling through to the image2text
// VLM path.
func isMinerULayoutModelID(ctx context.Context, db *gorm.DB, tenantID, selector string) bool {
	if db == nil || strings.TrimSpace(selector) == "" || strings.Contains(selector, "@") {
		return false
	}
	driver, err := gatewayDriver(ctx, tenantID, entity.ModelTypeOCR, selector)
	return err == nil && isMinerUDriver(driver)
}

// selectorNamesParser reports whether a lower-case parse_method or
// layout_recognizer value names a parser: whether match accepts the provider
// segment of a composite model@instance@provider selector or, with model,
// its model segment (the whole value when it has no "@"). The instance
// segment is a name the tenant chooses and is never read, so another
// provider's model on an instance named like a parser (such as
// "ndi-parse-low@paddleocr-prod@Nace") is not taken.
func selectorNamesParser(value string, model bool, match func(string) bool) bool {
	if !strings.Contains(value, "@") {
		return model && match(value)
	}
	name, _, provider, err := common.ParseCompositeModelName(value)
	return err == nil && (match(provider) || (model && match(name)))
}

// parserPrefix matches a selector segment that starts with prefix.
func parserPrefix(prefix string) func(string) bool {
	return func(segment string) bool { return strings.HasPrefix(segment, prefix) }
}

// isPaddleOCRDriver reports whether the model driver is a PaddleOCR variant
// (cloud "paddleocr" or local "paddleocr.local").
func isPaddleOCRDriver(driver modelModule.ModelDriver) bool {
	switch strings.ToLower(driver.Name()) {
	case "paddleocr", "paddleocr.local":
		return true
	}
	return false
}

// isPaddleOCRLayoutModelID reports whether layout - a bare tenant model UUID
// with no "model@instance@provider" composite hint - resolves to an active
// OCR model driven by a PaddleOCR provider (cloud "PaddleOCR" or local
// "PaddleOCR.local"). The web UI stores the tenant model UUID directly in
// layout_recognizer, so the raw value carries no provider spelling; this
// mirrors get_composite_model_name_by_id resolution of the same
// UUID before the PaddleOCR path is chosen.
func isPaddleOCRLayoutModelID(ctx context.Context, db *gorm.DB, tenantID, layout string) bool {
	if db == nil || strings.TrimSpace(layout) == "" || strings.Contains(layout, "@") {
		return false
	}
	driver, err := gatewayDriver(ctx, tenantID, entity.ModelTypeOCR, layout)
	return err == nil && isPaddleOCRDriver(driver)
}

// isSoMarkLayoutModelID reports whether selector - a bare tenant model UUID
// with no "model@instance@provider" composite hint - resolves to an active
// OCR model driven by the SoMark provider. Mirrors the PaddleOCR/MinerU
// probes: the raw UUID carries no provider spelling, so it must be resolved
// before the dispatch path is chosen instead of falling through to the
// image2text VLM path.
func isSoMarkLayoutModelID(ctx context.Context, db *gorm.DB, tenantID, selector string) bool {
	if db == nil || strings.TrimSpace(selector) == "" || strings.Contains(selector, "@") {
		return false
	}
	return ocrDriverIs(ctx, tenantID, selector, "somark")
}

// errNoSoMarkInstance marks the fall-through case: no tenant SoMark instance
// was resolvable for an empty selector, so the caller proceeds to the
// setup/env-driven parser path.
var errNoSoMarkInstance = errors.New("no tenant SoMark instance")

// dispatchSoMarkPDF runs the SoMark parser path with every request made through
// the gateway to the instance behind the tenant's model, so instance-driven
// parsing yields the same structured result (titles, tables, figures with
// layout) as the env-driven path. SoMark reads its key from a field of its
// form: the parser writes the gateway's marker there, and the gateway puts the
// instance's key in its place and nowhere else.
// handled reports whether the dispatch consumed the request: resolution
// failures for an explicit model selector are handled errors; when no tenant
// model was selected, the caller falls through to the setup/env-driven path.
func dispatchSoMarkPDF(
	ctx context.Context,
	db *gorm.DB,
	filename string,
	binary []byte,
	tenantID string,
	setup schema.ParserSetup,
	modelID string,
) (parser.ParseResult, bool, error) {
	// Group failover: resolution and parser configuration run once per
	// attempt and their errors are terminal; only the parse invocation
	// failure flips a gp- reference's current member inactive and replays.
	// Resolution failure for an empty selector still falls through to the
	// setup/env-driven parser path (handled=false).
	type soMarkTarget struct {
		parser *parser.PDFParser
		// modelID: the SoMark model (a gp- member when modelID is a gp-
		// group) the parser was configured against; the flip retires exactly
		// this member, never a re-picked one.
		modelID string
		// fromGroup: the invocation targeted the resolved group member's
		// instance. A request the gateway refused outright, as one to a member
		// with no address of its own, says nothing about any member's health.
		fromGroup bool
	}
	_, refIsGroup := common.ParseGroupModelRef(modelID)
	resolveTarget := func(ctx context.Context) (*soMarkTarget, error) {
		driver, err := ocrDriverOf(ctx, tenantID, modelID, "SoMark")
		if err != nil {
			if strings.TrimSpace(modelID) != "" {
				return nil, fmt.Errorf("parser: resolve selected SoMark model %q: %w", modelID, err)
			}
			// No tenant SoMark instance (or unresolvable selector): let the
			// setup/env-driven parser path handle the request.
			return nil, errNoSoMarkInstance
		}
		if !strings.EqualFold(driver.Name(), "somark") {
			return nil, fmt.Errorf(
				"parser: SoMark requires a SoMark OCR model; found %q. Please add a SoMark OCR model to your tenant", driver.Name())
		}

		p := parser.NewPDFParser()
		p.ConfigureFromSetup(setup)
		p.ParseMethod = "somark"
		p.SoMarkAPIKey = protocol.RelayCredential
		p.Do = relayTransport(driver)
		return &soMarkTarget{parser: p, modelID: gatewayModelOf(driver).modelID, fromGroup: refIsGroup}, nil
	}

	var result parser.ParseResult
	// Only flip while the failed invocation actually targeted the resolved
	// group member's instance.
	var attemptTarget *soMarkTarget
	failoverCanRetry := func(err error) bool {
		return attemptTarget != nil && attemptTarget.fromGroup && !gatewayRefused(err)
	}
	err := dao.InvokeWithGroupFailover(ctx, db, tenantID, entity.ModelTypeOCR, modelID,
		func(ctx context.Context) (*soMarkTarget, error) {
			attemptTarget = nil
			target, rerr := resolveTarget(ctx)
			if rerr == nil {
				attemptTarget = target
			}
			return target, rerr
		}, nil,
		func(ctx context.Context, target *soMarkTarget) error {
			res := target.parser.ParseWithResult(ctx, filename, binary)
			if res.Err != nil {
				return res.Err
			}
			result = res
			return nil
		}, func(t *soMarkTarget) string { return t.modelID }, failoverCanRetry)
	if err == errNoSoMarkInstance {
		return parser.ParseResult{}, false, nil
	}
	if err != nil {
		return parser.ParseResult{}, true, err
	}
	return result, true, nil
}
