// Package history provides functionalities for managing and retrieving file history.
package history

import (
	"net/http"

	"github.com/ethanrous/weblens/modules/wlerrors"
	"github.com/ethanrous/weblens/modules/wlstructs"
	"github.com/ethanrous/weblens/services/ctxservice"
	"github.com/ethanrous/weblens/services/journal"
	"github.com/ethanrous/weblens/services/reshape"
)

// GetPagedHistoryActions godoc
//
//	@ID			GetPagedHistoryActions
//	@Security	ApiKeyAuth[admin]
//
//	@Summary	Get a page of file actions
//	@Tags		Towers
//	@Produce	json
//	@Param		page		query	int							false	"Page number"
//	@Param		pageSize	query	int							false	"Number of items per page"
//	@Success	200			{array}	wlstructs.FileActionInfo	"File Actions"
//	@Failure	400
//	@Failure	404
//	@Failure	500
//	@Router		/tower/history [get]
func GetPagedHistoryActions(ctx ctxservice.RequestContext) {
	page, err := ctx.QueryInt("page")
	if err != nil {
		ctx.Error(http.StatusBadRequest, wlerrors.New("invalid page number"))

		return
	}

	pageSize, err := ctx.QueryIntDefault("pageSize", 50)
	if err != nil || pageSize < 1 {
		ctx.Error(http.StatusBadRequest, wlerrors.New("invalid page size"))

		return
	}

	actions, err := journal.GetActionsPage(ctx, int(pageSize), int(page))
	if err != nil {
		ctx.Error(http.StatusInternalServerError, wlerrors.Wrap(err, "failed to get actions"))

		return
	}

	actionInfos := make([]wlstructs.FileActionInfo, 0, len(actions))
	for _, action := range actions {
		actionInfos = append(actionInfos, reshape.FileActionToAdminFileActionInfo(action))
	}

	ctx.JSON(http.StatusOK, actionInfos)
}
