import {
  GeneratedDocumentError,
  GeneratedDocumentErrorKey,
  getDocumentDownloadError,
  getGeneratedDocumentErrorKey,
  getGeneratedDocumentErrorMessage,
  getGeneratedDocumentFailureText,
  isModelGatewayMessage,
  readGeneratedDocumentBlobError,
  toGeneratedDocumentError,
} from '../generated-document-error';

// Says the key it was asked for, so that a test can tell the keys apart.
const t = (key: string) => key;
type Said = { code: number; message: string; errorCode?: string };
const keyOf = (source?: Said) => getGeneratedDocumentErrorKey(source);
const textOf = (source?: Said) => getGeneratedDocumentErrorMessage(source, t);

describe('getGeneratedDocumentErrorKey', () => {
  it('maps each code the server answers with to its own text', () => {
    expect(keyOf({ code: 400, message: '' })).toBe(
      GeneratedDocumentErrorKey.BadRequest,
    );
    expect(keyOf({ code: 401, message: '' })).toBe(
      GeneratedDocumentErrorKey.Unauthorized,
    );
    expect(keyOf({ code: 403, message: '' })).toBe(
      GeneratedDocumentErrorKey.Forbidden,
    );
    expect(keyOf({ code: 404, message: '' })).toBe(
      GeneratedDocumentErrorKey.NotFound,
    );
    expect(keyOf({ code: 409, message: '' })).toBe(
      GeneratedDocumentErrorKey.Conflict,
    );
    expect(keyOf({ code: 429, message: '' })).toBe(
      GeneratedDocumentErrorKey.TooManyRequests,
    );
    expect(keyOf({ code: 500, message: '' })).toBe(
      GeneratedDocumentErrorKey.ServerError,
    );
    expect(keyOf({ code: 503, message: '' })).toBe(
      GeneratedDocumentErrorKey.ServiceUnavailable,
    );
  });

  it('says of a request that was not answered at all that the network failed', () => {
    expect(keyOf({ code: 0, message: '' })).toBe(
      GeneratedDocumentErrorKey.Network,
    );
    expect(keyOf({ code: 418, message: '' })).toBe(
      GeneratedDocumentErrorKey.Unknown,
    );
  });

  it('says of an error it was not given that it does not know it', () => {
    expect(keyOf(undefined)).toBe(GeneratedDocumentErrorKey.Unknown);
    expect(textOf(undefined)).toBe('generatedDocument.error.unknown');
  });

  // What the server says comes first: one code means different things.
  it.each([
    ['this generated document expired; generate it again', 'expired'],
    ['this generated document is not finished', 'notReady'],
    ['this generated document was already saved', 'alreadySaved'],
    ['the document was already started', 'busy'],
    [
      'this document has not expired and did not fail: revise it instead of generating it again',
      'notExpired',
    ],
    [
      'this document was a file kept as it was, and cannot be generated again: make it again from its source',
      'notAgain',
    ],
    [
      '"xlsx" cannot be generated: documents are made as Word (docx), PowerPoint (pptx, or pptx-images for a deck of page pictures) or PDF, or written out as Markdown, HTML or plain text',
      'unsupportedFormat',
    ],
    ['nothing to make a document of', 'empty'],
    ['this tag was not offered for the document: "文字太多"', 'unknownTag'],
    [
      'datasets cannot be linked here: save the document to your files',
      'datasetsNotLinkable',
    ],
    ['the document is too long for the model to revise whole', 'tooLong'],
    ['the answer was cut off before it was complete', 'cutOff'],
    [
      'this document was not written by a model and cannot be revised',
      'notReviseable',
    ],
    ['the document service is unavailable', 'serviceUnavailable'],
    ['the document service refused the request (HTTP 422)', 'serviceRefused'],
    ['the document service made no docx file', 'serviceNoFile'],
    [
      'the generation was interrupted before it finished: generate the document again',
      'interrupted',
    ],
  ])('reads "%s" as %s whatever the code', (message, key) => {
    expect(keyOf({ code: 409, message })).toBe(key);
    expect(keyOf({ code: 500, message })).toBe(key);
  });

  it('does not take a document that failed to be generated for a bad format', () => {
    expect(
      keyOf({ code: 500, message: 'the document could not be generated' }),
    ).toBe(GeneratedDocumentErrorKey.ServerError);
  });
});

describe('isModelGatewayMessage', () => {
  it('knows the refusals of the model gateway', () => {
    expect(isModelGatewayMessage('you are not allowed to use this model')).toBe(
      true,
    );
    expect(isModelGatewayMessage('the model was not found')).toBe(true);
    expect(isModelGatewayMessage('the model gateway is unavailable')).toBe(
      true,
    );
    expect(
      isModelGatewayMessage('the daily quota of the team is exceeded'),
    ).toBe(true);
  });

  it('knows one by the code the gateway answered with', () => {
    expect(isModelGatewayMessage('Anything at all', 'quota_exceeded')).toBe(
      true,
    );
    expect(isModelGatewayMessage('Anything at all', 'not_allowed')).toBe(true);
    expect(isModelGatewayMessage('Anything at all', 'unavailable')).toBe(true);
  });

  it('is not said of what the document service or the server said', () => {
    expect(isModelGatewayMessage('the document service is unavailable')).toBe(
      false,
    );
    expect(
      isModelGatewayMessage('this generated document is not finished'),
    ).toBe(false);
    expect(isModelGatewayMessage('the quota setting is missing', 'other')).toBe(
      false,
    );
  });
});

describe('getGeneratedDocumentErrorMessage', () => {
  it('says the key of the error', () => {
    expect(textOf({ code: 404, message: 'generated document not found' })).toBe(
      'generatedDocument.error.notFound',
    );
    expect(
      textOf({
        code: 409,
        message: 'this generated document was already saved',
      }),
    ).toBe('generatedDocument.error.alreadySaved');
    expect(textOf({ code: 0, message: '' })).toBe(
      'generatedDocument.error.network',
    );
  });

  // The gateway names the limit and how much of it is spent: only it can.
  it('shows what the model gateway said as it said it', () => {
    const refused = 'you are not allowed to use this model';
    expect(textOf({ code: 403, message: refused })).toBe(refused);
    expect(
      textOf({ code: 500, message: 'Team quota is exceeded', errorCode: 'x' }),
    ).toBe('Team quota is exceeded');
    expect(
      textOf({
        code: 503,
        message: 'Anything at all',
        errorCode: 'unavailable',
      }),
    ).toBe('Anything at all');
  });
});

describe('toGeneratedDocumentError', () => {
  it('reads the body of a request the server did not answer 200', () => {
    const error = toGeneratedDocumentError({
      response: {
        status: 404,
        data: { code: 404, message: 'generated document not found' },
      },
    });
    expect(error).toBeInstanceOf(GeneratedDocumentError);
    expect(error.code).toBe(404);
    expect(error.message).toBe('generated document not found');
  });

  it('takes the status for the code of a body that says none', () => {
    const error = toGeneratedDocumentError({
      response: { status: 503, data: { message: 'Service Unavailable' } },
    });
    expect(error.code).toBe(503);
    expect(error.message).toBe('Service Unavailable');
  });

  it('says of a request that never reached a server that nothing answered', () => {
    const error = toGeneratedDocumentError(new Error('Network Error'));
    expect(error.code).toBe(0);
    expect(getGeneratedDocumentErrorMessage(error, t)).toBe(
      'generatedDocument.error.network',
    );
  });

  it('gives back an error it made itself', () => {
    const first = new GeneratedDocumentError({ code: 409, message: 'busy' });
    expect(toGeneratedDocumentError(first)).toBe(first);
  });
});

describe('readGeneratedDocumentBlobError', () => {
  it('reads the error out of a blob of JSON a download answered with', async () => {
    const blob = new Blob(
      [
        JSON.stringify({
          code: 409,
          message: 'this generated document expired; generate it again',
        }),
      ],
      { type: 'application/json' },
    );
    const error = await readGeneratedDocumentBlobError(blob);
    expect(error?.code).toBe(409);
    expect(keyOf(error)).toBe(GeneratedDocumentErrorKey.Expired);
  });

  it('leaves a real file alone', async () => {
    const file = new Blob(['%PDF-1.7'], { type: 'application/pdf' });
    await expect(readGeneratedDocumentBlobError(file)).resolves.toBeUndefined();
  });

  it('leaves a JSON body alone that is not an error', async () => {
    const body = new Blob([JSON.stringify({ message: 'nothing' })], {
      type: 'application/json',
    });
    await expect(readGeneratedDocumentBlobError(body)).resolves.toBeUndefined();
  });
});

describe('getGeneratedDocumentFailureText', () => {
  it('says nothing of a document that did not fail', () => {
    expect(getGeneratedDocumentFailureText(undefined, t)).toBe('');
    expect(getGeneratedDocumentFailureText('', t)).toBe('');
  });

  it('quotes what the model gateway refused', () => {
    expect(getGeneratedDocumentFailureText('the model was not found', t)).toBe(
      'the model was not found',
    );
  });

  it('names what the server said in words of its own', () => {
    expect(
      getGeneratedDocumentFailureText(
        'the document could not be generated: the document service is unavailable',
        t,
      ),
    ).toBe('generatedDocument.error.serviceUnavailable');
    expect(
      getGeneratedDocumentFailureText(
        'the generation was interrupted before it finished: generate the document again',
        t,
      ),
    ).toBe('generatedDocument.error.interrupted');
  });

  it('says of a model that did not write the document that it did not', () => {
    expect(
      getGeneratedDocumentFailureText(
        `gpt-x cannot write a document: it answers with 4096 tokens at most`,
        t,
      ),
    ).toBe('generatedDocument.error.modelFailed');
    expect(
      getGeneratedDocumentFailureText(
        'the document could not be generated: the model could not be asked: timeout',
        t,
      ),
    ).toBe('generatedDocument.error.modelFailed');
  });

  // A reason nobody worded here is the only explanation there is.
  it('shows a reason it does not know as the server wrote it', () => {
    expect(
      getGeneratedDocumentFailureText(
        'the document could not be generated: disk full',
        t,
      ),
    ).toBe('the document could not be generated: disk full');
  });
});

describe('download response boundaries', () => {
  it('rejects mislabeled HTML, truncated PDFs and inconsistent sizes', async () => {
    const valid = new Blob(['%PDF-1.7\nsynthetic\n%%EOF\n']);
    const truncated = new Blob(['%PDF-1.7\nsynthetic']);
    const html = new Blob(['<html>error</html>'], { type: 'application/octet-stream' });
    expect(await getDocumentDownloadError(valid, 'test.pdf', t, valid.size)).toBeUndefined();
    for (const blob of [html, truncated]) {
      expect(await getDocumentDownloadError(blob, 'test.PDF', t)).toBe('generatedDocument.invalidDownload');
    }
    expect(await getDocumentDownloadError(valid, 'test.pdf', t, valid.size + 1)).toBe('generatedDocument.invalidDownload');
  });
});
