package service

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"hanhai-mingwei/internal/common"
	"hanhai-mingwei/internal/dao"
	"hanhai-mingwei/internal/entity"
	"hanhai-mingwei/internal/permission"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const customModelProvider = "OpenAI-API-Compatible"
const customModelInstancePrefix = "custom-chat-"

// The kinds a model is saved as. A chat model answers; an embedding model
// turns texts into vectors, which is what a knowledge base is indexed with.
const (
	adminCustomChat      = "chat"
	adminCustomEmbedding = "embedding"
)

type AdminCustomModel struct {
	ID        string `json:"id"`
	ModelName string `json:"model_name"`
	ModelType string `json:"model_type"`
	BaseURL   string `json:"base_url"`
	HasAPIKey bool   `json:"has_api_key"`
	Editable  bool   `json:"editable"`
	Default   bool   `json:"is_default"`
	Verified  bool   `json:"verified"`
}

type AdminCustomModelInput struct {
	ModelName string `json:"model_name"`
	BaseURL   string `json:"base_url"`
	APIKey    string `json:"api_key"`
}

func normalizeAdminCustomModelInput(in *AdminCustomModelInput) string {
	in.BaseURL = strings.TrimRight(strings.TrimSpace(in.BaseURL), "/")
	in.ModelName = strings.TrimSpace(in.ModelName)
	in.APIKey = strings.TrimSpace(in.APIKey)
	if !utf8.ValidString(in.ModelName) || utf8.RuneCountInString(in.ModelName) > 128 || in.ModelName == "" || strings.ContainsAny(in.ModelName, "@#") || strings.ContainsFunc(in.ModelName, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }) {
		return "invalid-model"
	}
	u, err := url.Parse(in.BaseURL)
	if err != nil || u == nil || u.Hostname() == "" || (u.Scheme != "http" && u.Scheme != "https") || u.User != nil || u.RawQuery != "" || u.ForceQuery || strings.ContainsAny(in.BaseURL, "?#\\") || len(in.BaseURL) > 400 {
		return "invalid-url"
	}
	// The adapter appends the Chat Completions route. Accept pasted full
	// standard routes without appending the route a second time.
	in.BaseURL = strings.TrimSuffix(in.BaseURL, "/chat/completions")
	if len(in.APIKey) > 4096 || strings.ContainsFunc(in.APIKey, unicode.IsControl) {
		return "invalid-key"
	}
	return ""
}

type adminCustomModelRow struct {
	ID            string
	ModelName     string
	ModelType     int
	InstanceID    string
	InstanceName  string
	ProviderID    string
	ProviderName  string
	InstanceExtra string
	ModelExtra    string
	HasAPIKey     bool
}

func (row adminCustomModelRow) safe() AdminCustomModel {
	var extra struct {
		BaseURL string `json:"base_url"`
	}
	_ = json.Unmarshal([]byte(row.InstanceExtra), &extra)
	u, err := url.Parse(extra.BaseURL)
	if err != nil || u == nil || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || (u.Scheme != "http" && u.Scheme != "https") {
		extra.BaseURL = ""
	}
	editable := strings.EqualFold(row.ProviderName, customModelProvider) && strings.HasPrefix(row.InstanceName, customModelInstancePrefix)
	var meta struct{ Verify string }
	_ = json.Unmarshal([]byte(row.ModelExtra), &meta)
	return AdminCustomModel{ID: row.ID, ModelName: row.ModelName, ModelType: adminCustomModelKind(row.ModelType), BaseURL: extra.BaseURL, HasAPIKey: row.HasAPIKey, Editable: editable, Verified: editable && meta.Verify == "success" && row.HasAPIKey && extra.BaseURL != ""}
}

// adminCustomModelKind is the kind a saved model row is used as.
func adminCustomModelKind(modelType int) string {
	if entity.ModelType(modelType) == entity.ModelTypeEmbedding {
		return adminCustomEmbedding
	}
	return adminCustomChat
}

func adminCustomModelTypeOf(kind string) int {
	if kind == adminCustomEmbedding {
		return int(entity.ModelTypeEmbedding)
	}
	return int(entity.ModelTypeChat)
}

func adminCustomModelQuery(db *gorm.DB, ctx context.Context, tenantID, owner string) *gorm.DB {
	return db.WithContext(ctx).Table("tenant_model AS m").
		Select("m.id, m.extra AS model_extra, m.model_name, m.model_type, m.instance_id, i.instance_name, i.extra AS instance_extra, CASE WHEN i.api_key <> '' THEN 1 ELSE 0 END AS has_api_key, p.id AS provider_id, p.provider_name").
		Joins("JOIN tenant_model_instance i ON i.id = m.instance_id AND i.provider_id = m.provider_id").
		Joins("JOIN tenant_model_provider p ON p.id = i.provider_id").
		Where("p.tenant_id = ? AND p.user_id = ? AND m.status = ? AND i.status = ?", tenantID, owner, "active", "active")
}

// ModelAdminWorkspace resolves an empty Community session using the same
// rules as the rest of the model service, before checking the active role.
func ModelAdminWorkspace(ctx context.Context) (string, error) {
	id, err := requireTeamAdminTenantID(ctx)
	if err != nil {
		return "", err
	}
	return id, permission.NewDatabaseChecker(dao.DB).CheckTenant(ctx, id, permission.TenantAdmin)
}

func (m *ModelProviderService) ListAdminCustomModels(ctx context.Context) ([]AdminCustomModel, error) {
	tenantID, err := requireCurrentTenantID(ctx)
	if err != nil {
		return nil, err
	}
	owner, err := m.configurationOwner(ctx, tenantID)
	if err != nil {
		return nil, err
	}
	membership, err := m.userTenantDAO.GetOwnerByTenantID(ctx, dao.DB, tenantID)
	if err != nil {
		return nil, err
	}
	var rows []adminCustomModelRow
	if err = adminCustomModelQuery(dao.DB, ctx, tenantID, owner).Order("m.model_name, m.id").Scan(&rows).Error; err != nil {
		return nil, err
	}
	result := make([]AdminCustomModel, 0, len(rows))
	check := permission.NewDatabaseChecker(dao.DB)
	for _, row := range rows {
		if check.CheckResource(ctx, permission.ResourceRef{Kind: permission.ResourceKindModel, ID: row.ID}, permission.OperationRead) != nil {
			continue
		}
		item := row.safe()
		item.Default = isTeamDefault(membership, row)
		if item.Editable && check.CheckResource(ctx, permission.ResourceRef{Kind: permission.ResourceKindModelInstance, ID: row.InstanceID}, permission.OperationUpdate) != nil {
			item.Editable = false
		}
		result = append(result, item)
	}
	return result, nil
}

var errAdminCustomConflict = errors.New("model config concurrently changed")

func (m *ModelProviderService) SaveAdminCustomModel(ctx context.Context, id string, in AdminCustomModelInput) (AdminCustomModel, string) {
	var out AdminCustomModel
	if problem := normalizeAdminCustomModelInput(&in); problem != "" {
		return out, problem
	}
	tenantID, err := requireCurrentTenantID(ctx)
	if err != nil {
		return out, "forbidden"
	}
	owner, err := m.configurationOwner(ctx, tenantID)
	if err != nil {
		return out, "forbidden"
	}
	check := permission.NewDatabaseChecker(dao.DB)
	if check.CheckTenant(ctx, tenantID, permission.TenantAdmin) != nil {
		return out, "forbidden"
	}
	var previous adminCustomModelRow
	var original *entity.TenantModelInstance
	var originalModel *entity.TenantModel
	key := in.APIKey
	if id != "" {
		if err := adminCustomModelQuery(dao.DB, ctx, tenantID, owner).Where("m.id = ?", id).Take(&previous).Error; err != nil || !previous.safe().Editable {
			return out, "not-editable"
		}
		if check.CheckResource(ctx, permission.ResourceRef{Kind: permission.ResourceKindModelInstance, ID: previous.InstanceID}, permission.OperationUpdate) != nil ||
			check.CheckResource(ctx, permission.ResourceRef{Kind: permission.ResourceKindModel, ID: id}, permission.OperationUpdate) != nil {
			return out, "forbidden"
		}
		original, err = m.modelInstanceDAO.GetByID(ctx, dao.DB, previous.InstanceID)
		if err != nil {
			return out, "not-editable"
		}
		originalModel, err = m.modelDAO.GetByID(ctx, dao.DB, id)
		if err != nil {
			return out, "not-editable"
		}
		if key == "" {
			if in.BaseURL != previous.safe().BaseURL {
				return out, "key-required"
			}
			key = original.APIKey
		}
	}
	if key == "" {
		return out, "key-required"
	}
	kind, problem := probeAdminCustomModel(ctx, in.BaseURL, in.ModelName, key)
	if problem != "" {
		return out, problem
	}
	err = dao.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		checker := permission.NewDatabaseChecker(tx)
		if err := checker.CheckTenant(ctx, tenantID, permission.TenantAdmin); err != nil {
			return err
		}
		membership, err := m.lockTeamModelOwner(ctx, tx, tenantID, owner)
		if err != nil {
			return err
		}
		if id == "" {
			if err := checker.CheckFeature(ctx, "model_provider", permission.ActionEnable); err != nil {
				return err
			}
			if err := checker.CheckFeature(ctx, permission.Feature("model_provider::"+customModelProvider), permission.ActionEnable); err != nil {
				return err
			}
			p, err := m.modelProviderDAO.GetByTenantIDAndUserIDAndProviderName(ctx, tx, tenantID, owner, customModelProvider)
			if errors.Is(err, gorm.ErrRecordNotFound) {
				p = &entity.TenantModelProvider{ID: common.GenerateToken(), TenantID: tenantID, UserID: owner, ProviderName: customModelProvider}
				if err = m.modelProviderDAO.Create(ctx, tx, p); err != nil {
					return err
				}
				if err = checker.GrantResourceOwner(ctx, permission.ResourceRef{Kind: permission.ResourceKindModelProvider, ID: p.ID}); err != nil {
					return err
				}
			} else if err != nil {
				return err
			} else if err = checker.CheckResource(ctx, permission.ResourceRef{Kind: permission.ResourceKindModelProvider, ID: p.ID}, permission.OperationCreate); err != nil {
				return err
			}
			iid := common.GenerateToken()
			extra, _ := json.Marshal(map[string]string{"base_url": in.BaseURL})
			instance := &entity.TenantModelInstance{ID: iid, InstanceName: customModelInstancePrefix + iid, ProviderID: p.ID, APIKey: key, Status: "active", Extra: string(extra)}
			if err = m.modelInstanceDAO.Create(ctx, tx, instance); err != nil {
				return err
			}
			if err = checker.GrantResourceOwner(ctx, permission.ResourceRef{Kind: permission.ResourceKindModelInstance, ID: iid}); err != nil {
				return err
			}
			if err = m.addModelToInstance(ctx, tx, p, instance, CreateInstanceModelInfo{ModelName: in.ModelName, ModelTypes: []string{kind}, Extra: map[string]interface{}{"verify": "success"}}); err != nil {
				return err
			}
			model, err := m.modelDAO.GetModelByProviderIDAndInstanceIDAndModelName(ctx, tx, p.ID, iid, in.ModelName)
			if err != nil {
				return err
			}
			id = model.ID
			// The first model saved of a kind is the team's default of that kind.
			if teamDefaultUnset(membership, kind) {
				out.Default = true
				return setTeamDefault(ctx, tx, membership, kind, id)
			}
			return nil
		}
		if err := checker.CheckResource(ctx, permission.ResourceRef{Kind: permission.ResourceKindModelInstance, ID: original.ID}, permission.OperationUpdate); err != nil {
			return err
		}
		if err := checker.CheckResource(ctx, permission.ResourceRef{Kind: permission.ResourceKindModel, ID: id}, permission.OperationUpdate); err != nil {
			return err
		}
		// Saved again, the model is used as what the probe finds it to be now.
		typed := previous
		typed.ModelType = adminCustomModelTypeOf(kind)
		retyped := adminCustomModelKind(previous.ModelType) != kind
		out.Default = isTeamDefault(membership, typed)
		if retyped && isTeamDefault(membership, previous) {
			// A model that is no longer of the kind it was the default of
			// leaves that default: a team is not answered by an embedding model.
			if err := clearTeamDefault(ctx, tx, membership, adminCustomModelKind(previous.ModelType)); err != nil {
				return err
			}
		}
		var current entity.TenantModelInstance
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Take(&current, "id = ? AND status = ?", original.ID, "active").Error; err != nil {
			return err
		}
		if current.APIKey != original.APIKey || current.Extra != original.Extra || current.ProviderID != original.ProviderID {
			return errAdminCustomConflict
		}
		var currentModel entity.TenantModel
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Take(&currentModel, "id = ? AND instance_id = ? AND status = ?", id, current.ID, "active").Error; err != nil {
			return err
		}
		if currentModel.ModelName != originalModel.ModelName || currentModel.Extra != originalModel.Extra {
			return errAdminCustomConflict
		}
		var count int64
		if err := tx.Model(&entity.TenantModel{}).Where("instance_id = ?", current.ID).Count(&count).Error; err != nil {
			return err
		}
		if count != 1 {
			return errAdminCustomConflict
		}
		instanceExtra := map[string]interface{}{}
		modelExtra := map[string]interface{}{}
		if err := json.Unmarshal([]byte(current.Extra), &instanceExtra); err != nil {
			return err
		}
		if err := json.Unmarshal([]byte(currentModel.Extra), &modelExtra); err != nil {
			return err
		}
		if instanceExtra == nil || modelExtra == nil {
			return errAdminCustomConflict
		}
		instanceExtra["base_url"] = in.BaseURL
		modelExtra["verify"] = "success"
		ie, _ := json.Marshal(instanceExtra)
		me, _ := json.Marshal(modelExtra)
		if err := m.modelInstanceDAO.UpdateByID(ctx, tx, current.ID, map[string]interface{}{"api_key": key, "extra": string(ie)}); err != nil {
			return err
		}
		if err := m.modelDAO.UpdateByID(ctx, tx, id, map[string]interface{}{"model_name": in.ModelName, "model_type": typed.ModelType, "extra": string(me)}); err != nil {
			return err
		}
		if retyped && teamDefaultUnset(membership, kind) {
			// Of another kind than it was, it is the first of that kind as much
			// as a model saved anew is, and is the team's default of it.
			out.Default = true
			return setTeamDefault(ctx, tx, membership, kind, id)
		}
		return nil
	})
	if errors.Is(err, errAdminCustomConflict) {
		return out, "model-conflict"
	}
	if err != nil {
		return out, "save-failed"
	}
	return AdminCustomModel{ID: id, ModelName: in.ModelName, ModelType: kind, BaseURL: in.BaseURL, HasAPIKey: true, Editable: true, Verified: true, Default: out.Default}, ""
}

// probeAdminCustomModel asks the model and says which kind it is: a model that
// turns a text into a vector is an embedding model, which is what a knowledge
// base is indexed with; any other model is asked to answer, and is a chat
// model when it does. The vector is asked for first: an embedding service
// answers a question too, with text that means nothing, so what it answers
// cannot tell the two apart. The second return is why the model cannot be
// saved, and "" when it can.
func probeAdminCustomModel(ctx context.Context, baseURL, model, key string) (string, string) {
	ctx, cancel := context.WithTimeout(ctx, 18*time.Second)
	defer cancel()
	// The model is called through the OpenAI-compatible driver, which reaches a
	// service where its owner runs it, on a private network included (it is
	// built on the vLLM driver). The probe is held to what the calls are: the
	// scheme and a host, and not public routability, which answered every
	// intranet model as unreachable.
	client := *common.GetSchemeSafeHTTPClient()
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	if kind, problem := probeAdminEmbeddingModel(ctx, &client, baseURL, model, key); kind != "" || problem != "" {
		return kind, problem
	}
	if problem := probeAdminChatModel(ctx, &client, baseURL, model, key); problem != "" {
		return "", problem
	}
	return adminCustomChat, ""
}

// adminCustomRequest posts a JSON body to the model's service with its key.
func adminCustomRequest(ctx context.Context, client *http.Client, address, key string, body any) (*http.Response, error) {
	payload, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, address, bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+key)
	return client.Do(req)
}

// probeAdminEmbeddingModel asks for the vector of one text. It names the model
// an embedding model when a vector comes back, and says why the service
// refused where that is the service's own answer (the key, the rate). Every
// other answer leaves the kind open, "" and "": a service that does not
// embed is simply asked to answer instead.
func probeAdminEmbeddingModel(ctx context.Context, client *http.Client, baseURL, model, key string) (string, string) {
	res, err := adminCustomRequest(ctx, client, baseURL+"/embeddings", key, map[string]interface{}{"model": model, "input": "ping"})
	if err != nil {
		if ctx.Err() != nil {
			return "", "timeout"
		}
		return "", ""
	}
	defer res.Body.Close()
	switch res.StatusCode {
	case http.StatusOK:
	case http.StatusUnauthorized, http.StatusForbidden:
		return "", "invalid-key"
	case http.StatusTooManyRequests:
		return "", "rate-limited"
	default:
		return "", ""
	}
	var reply struct {
		Data []struct {
			Embedding []float64 `json:"embedding"`
		} `json:"data"`
		Error json.RawMessage `json:"error"`
	}
	if json.NewDecoder(io.LimitReader(res.Body, 4<<20)).Decode(&reply) != nil || (len(reply.Error) > 0 && !bytes.Equal(reply.Error, []byte("null"))) || len(reply.Data) == 0 || len(reply.Data[0].Embedding) == 0 {
		return "", ""
	}
	return adminCustomEmbedding, ""
}

// probeAdminChatModel asks the model to answer and says why it cannot be saved:
// the key, the model, the rate, the connection, or an answer that is no
// answer. "" when the model answers.
func probeAdminChatModel(ctx context.Context, client *http.Client, baseURL, model, key string) string {
	res, err := adminCustomRequest(ctx, client, baseURL+"/chat/completions", key, map[string]interface{}{
		// The budget has to cover a thinking model's reasoning before its
		// answer: 32 tokens left nothing for the reply, and every thinking
		// model was refused as one that never answers.
		"model": model, "max_tokens": 2048, "stream": false,
		"messages": []map[string]string{{"role": "user", "content": "Reply OK."}},
	})
	if err != nil {
		if ctx.Err() != nil {
			return "timeout"
		}
		return "connection-failed"
	}
	defer res.Body.Close()
	switch res.StatusCode {
	case http.StatusOK:
	case http.StatusUnauthorized, http.StatusForbidden:
		return "invalid-key"
	case http.StatusNotFound:
		return "model-not-found"
	case http.StatusTooManyRequests:
		return "rate-limited"
	default:
		return "connection-failed"
	}
	var reply struct {
		Choices []struct {
			Message struct {
				Role    string `json:"role"`
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
		Error json.RawMessage `json:"error"`
	}
	if json.NewDecoder(io.LimitReader(res.Body, 64<<10)).Decode(&reply) != nil || (len(reply.Error) > 0 && !bytes.Equal(reply.Error, []byte("null"))) || len(reply.Choices) == 0 {
		return "invalid-reply"
	}
	if msg := reply.Choices[0].Message; msg.Role != "assistant" || strings.TrimSpace(msg.Content) == "" {
		return "invalid-reply"
	}
	return ""
}

// teamDefaultSlots are the places the team's default of a model kind is kept:
// what the owner chose, and the one set for the whole team.
func teamDefaultSlots(owner *entity.UserTenant, kind string) (personal *string, team *string) {
	if kind == adminCustomEmbedding {
		return &owner.EmbdID, owner.TenantEmbdID
	}
	return &owner.LLMID, owner.TenantLLMID
}

// isTeamDefault says whether the model is the team's default of its own kind:
// a chat model of the chat slot, an embedding model of the embedding one.
func isTeamDefault(owner *entity.UserTenant, row adminCustomModelRow) bool {
	personal, team := teamDefaultSlots(owner, adminCustomModelKind(row.ModelType))
	if team != nil && *team != "" {
		return *team == row.ID
	}
	return *personal == row.ID
}

// teamDefaultUnset says whether the team has no default of a kind.
func teamDefaultUnset(owner *entity.UserTenant, kind string) bool {
	personal, team := teamDefaultSlots(owner, kind)
	return *personal == "" && (team == nil || *team == "")
}

// teamDefaultColumns are the membership columns of a kind's default.
func teamDefaultColumns(kind string) (personal, team string) {
	if kind == adminCustomEmbedding {
		return "embd_id", "tenant_embd_id"
	}
	return "llm_id", "tenant_llm_id"
}

// Serialize changes to the shared slot with saving and editing team models.
// The DAO may synthesize an owner for a legacy tenant. Never write through it.
func (m *ModelProviderService) lockTeamModelOwner(ctx context.Context, tx *gorm.DB, tenantID, owner string) (*entity.UserTenant, error) {
	row, err := m.userTenantDAO.GetOwnerByTenantID(ctx, tx.Clauses(clause.Locking{Strength: "UPDATE"}), tenantID)
	if err != nil {
		return nil, err
	}
	if row.Status == nil || *row.Status != entity.TenantMembershipStatusJoined || row.UserID != owner || row.TenantID != tenantID {
		return nil, errAdminCustomConflict
	}
	return row, nil
}

// setTeamDefault makes a model the team's default of its kind.
func setTeamDefault(ctx context.Context, db *gorm.DB, owner *entity.UserTenant, kind, id string) error {
	return updateTeamDefault(ctx, db, owner, kind, id)
}

// clearTeamDefault leaves the team with no default of a kind.
func clearTeamDefault(ctx context.Context, db *gorm.DB, owner *entity.UserTenant, kind string) error {
	return updateTeamDefault(ctx, db, owner, kind, "")
}

func updateTeamDefault(ctx context.Context, db *gorm.DB, owner *entity.UserTenant, kind, id string) error {
	personal, team := teamDefaultColumns(kind)
	return db.WithContext(ctx).Model(&entity.UserTenant{}).Where("user_id = ? AND tenant_id = ? AND status = ?", owner.UserID, owner.TenantID, entity.TenantMembershipStatusJoined).
		Updates(map[string]any{personal: id, team: id}).Error
}

// SelectTeamChatModel makes a saved model the team's default of its kind: the
// chat model members are answered by, or the embedding model their knowledge
// bases are indexed with.
func (m *ModelProviderService) SelectTeamChatModel(ctx context.Context, id string) error {
	tenantID, err := requireCurrentTenantID(ctx)
	if err != nil {
		return err
	}
	owner, err := m.configurationOwner(ctx, tenantID)
	if err != nil {
		return err
	}
	return dao.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		check := permission.NewDatabaseChecker(tx)
		if err := check.CheckTenant(ctx, tenantID, permission.TenantAdmin); err != nil {
			return err
		}
		member, err := m.lockTeamModelOwner(ctx, tx, tenantID, owner)
		if err != nil {
			return err
		}
		var row adminCustomModelRow
		if err := adminCustomModelQuery(tx, ctx, tenantID, owner).Where("m.id = ?", id).Clauses(clause.Locking{Strength: "UPDATE"}).Take(&row).Error; err != nil {
			return err
		}
		if !row.safe().Verified {
			return errAdminCustomConflict
		}
		for _, ref := range []permission.ResourceRef{{Kind: permission.ResourceKindModelInstance, ID: row.InstanceID}, {Kind: permission.ResourceKindModel, ID: id}} {
			if err := check.CheckResource(ctx, ref, permission.OperationUse); err != nil {
				return err
			}
		}
		return setTeamDefault(ctx, tx, member, adminCustomModelKind(row.ModelType), id)
	})
}
