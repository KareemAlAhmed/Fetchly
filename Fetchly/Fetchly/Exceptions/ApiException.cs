using System;
using System.Collections.Generic;
using System.Linq;
using System.Text;
using System.Threading.Tasks;

namespace Fetchly.Exceptions
{
    public class ApiException : Exception
    {
        public int StatusCode { get; }
        public string Body { get; }

        public ApiException(int statusCode, string body)
            : base($"API error {statusCode}: {body}")
        {
            StatusCode = statusCode;
            Body = body;
        }
    }
    public record ConflictResponse(string Error, string? CoveredBy);
}
