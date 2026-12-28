/*
 *  Copyright 2026 The InfiniFlow Authors. All Rights Reserved.
 *
 *  Licensed under the Apache License, Version 2.0 (the "License");
 *  you may not use this file except in compliance with the License.
 *  You may obtain a copy of the License at
 *
 *      http://www.apache.org/licenses/LICENSE-2.0
 *
 *  Unless required by applicable law or agreed to in writing, software
 *  distributed under the License is distributed on an "AS IS" BASIS,
 *  WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
 *  See the License for the specific language governing permissions and
 *  limitations under the License.
 */

import message from '@/components/ui/message';
import { Authorization } from '@/constants/authorization';
import { handleEnterpriseResponseError } from '@/ee/utils/response-private';
import { ResponseType } from '@/interfaces/database/base';
import i18n from '@/locales/config';
import authorizationUtil, {
  getAuthorization,
  redirectToLogin,
} from '@/utils/authorization-util';
import notification from '@/utils/notification';
import axios, { type AxiosResponse } from 'axios';
import { convertTheKeysOfTheObjectToSnake, isFormData } from './common-util';
import { setCachedLlmList } from './llm-cache';
import { addTenantParams } from './llm-util';
import {
  announcePermissionRefused,
  getServerErrorMessage,
  isGatewayRefusalStatus,
  RefusalToastDurationSeconds,
} from './server-error';

const FAILED_TO_FETCH = 'Failed to fetch';

export const RetcodeMessage = {
  200: i18n.t('message.200'),
  201: i18n.t('message.201'),
  202: i18n.t('message.202'),
  204: i18n.t('message.204'),
  400: i18n.t('message.400'),
  401: i18n.t('message.401'),
  403: i18n.t('message.403'),
  404: i18n.t('message.404'),
  406: i18n.t('message.406'),
  410: i18n.t('message.410'),
  413: i18n.t('message.413'),
  422: i18n.t('message.422'),
  500: i18n.t('message.500'),
  502: i18n.t('message.502'),
  503: i18n.t('message.503'),
  504: i18n.t('message.504'),
};
export type ResultCode =
  | 200
  | 201
  | 202
  | 204
  | 400
  | 401
  | 403
  | 404
  | 406
  | 410
  | 413
  | 422
  | 500
  | 502
  | 503
  | 504;

/** What axios rejects a request with: the failed response, when there is one. */
type RequestError = {
  response?: AxiosResponse<ResponseType>;
  message: string;
};

const errorHandler = (error: RequestError): AxiosResponse<ResponseType> => {
  const { response } = error;
  if (error.message === FAILED_TO_FETCH) {
    notification.error({
      description: i18n.t('message.networkAnomalyDescription'),
      message: i18n.t('message.networkAnomaly'),
    });
  } else {
    if (response && response.status) {
      // What the server said comes first: a refusal of the model gateway
      // names the limit that was hit and how much of it is used.
      const errorText =
        getServerErrorMessage(response.data) ||
        RetcodeMessage[response.status as ResultCode] ||
        response.statusText;
      // An axios response keeps the address under `config`; there is none
      // when the request never reached a server.
      const { status } = response;
      const url = response.config?.url;
      if (status === 403) {
        announcePermissionRefused();
      }
      notification.error({
        message: `${i18n.t('message.requestError')} ${status}: ${url}`,
        description: errorText,
        duration: isGatewayRefusalStatus(status)
          ? RefusalToastDurationSeconds
          : undefined,
      });
    }
  }
  return (
    response ??
    ({ data: { code: 1999 } } as unknown as AxiosResponse<ResponseType>)
  );
};

// avoid duplicate 401 redirects
let isRedirecting = false;

// A shared link uses its own authorization. A pending request can also
// finish after the user has changed accounts or workspaces. Never clear a
// different session, and never retry the denied request as that user.
function handleUnauthorized(
  config: AxiosResponse['config'] | undefined,
  reason?: string,
) {
  if (isRedirecting) return;
  const active = authorizationUtil.getAuthorization();
  const sent = config?.headers?.get?.(Authorization);
  const sameSession = !active || active === sent;
  if (sameSession) isRedirecting = true;
  const text = reason || RetcodeMessage[401];
  notification.error({ message: text, description: text, duration: 3 });
  if (sameSession) {
    authorizationUtil.removeAll();
    redirectToLogin();
  }
}

// The signal of the workspace scope requests are sent in. A team switch ends
// the scope, so what was still in flight for the previous team is cancelled
// instead of landing in the pages of the next one.
let scopeController = new AbortController();

export function abortPendingRequests() {
  scopeController.abort();
  scopeController = new AbortController();
}

const request = axios.create({
  //   errorHandler,
  timeout: 300000,
  //   getResponse: true,
});

request.interceptors.request.use(
  (config) => {
    const data = convertTheKeysOfTheObjectToSnake(config.data);
    const params = convertTheKeysOfTheObjectToSnake(config.params);

    // Add tenant parameters to data
    const dataWithTenantParams = isFormData(data)
      ? data
      : addTenantParams(data, config.url);

    const newConfig = {
      ...config,
      signal: config.signal ?? scopeController.signal,
      data: dataWithTenantParams,
      params,
    };

    // Skip token if explicitly requested
    if (!(newConfig as any).skipToken) {
      newConfig.headers.set(Authorization, getAuthorization());
    }

    return newConfig;
  },
  function (error) {
    return Promise.reject(error);
  },
);

request.interceptors.response.use(
  async (response) => {
    if (response?.status === 413 || response?.status === 504) {
      message.error(RetcodeMessage[response?.status as ResultCode]);
    }

    if (response.config.responseType === 'blob') {
      return response;
    }
    const data = response?.data;

    // Update LLM list cache when fetching my_llm or llm_list
    if (data?.code === 0 && data?.data) {
      const url = response?.config?.url || '';
      if (url.includes('/v1/llm/my_llms') || url.includes('/v1/llm/list')) {
        setCachedLlmList(
          data.data,
          response.config.headers?.get?.(Authorization),
        );
      }
    }

    const skipErrorNotification = (response.config as any)
      ?.skipGlobalErrorNotification;
    if (data?.code === 100 && !skipErrorNotification) {
      message.error(data?.message);
    } else if (data?.code === 401) {
      handleUnauthorized(response.config, data.message);
    } else if (data?.code !== 0 && !skipErrorNotification) {
      if (!(await handleEnterpriseResponseError(data, response.config))) {
        notification.error({
          message: `${i18n.t('message.hint')} : ${data?.code}`,
          description: data?.message,
          duration: 3,
        });
      }
    }
    return response;
  },
  function (error) {
    // Handle HTTP 401 (token expired / invalid)
    const status = error?.response?.status;
    if (status === 401) {
      handleUnauthorized(error?.config ?? error?.response?.config, error?.response?.data?.message);
      return Promise.reject(error);
    }

    if (!(error?.config as any)?.skipGlobalErrorNotification) {
      errorHandler(error);
    }
    return Promise.reject(error);
  },
);

export default request;

export const get = (url: string) => {
  return request.get(url);
};

export const post = (url: string, body: any) => {
  return request.post(url, { data: body });
};

export const drop = () => {};

export const put = () => {};
